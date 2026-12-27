package export

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/lealencar/lazydb/internal/db"
	"github.com/parquet-go/parquet-go/deprecated"
	"github.com/parquet-go/parquet-go/encoding/plain"
	"github.com/parquet-go/parquet-go/encoding/rle"
	"github.com/parquet-go/parquet-go/encoding/thrift"
	"github.com/parquet-go/parquet-go/format"
)

const (
	parquetGroupRows  = 16_384
	parquetGroupBytes = 4 << 20
	// A file footer needs one descriptor per column per group. Bound that
	// separately from page data, including for very wide or very long inputs.
	parquetMaxChunks  = 32_768
	parquetMaxColumns = 256
	parquetMaxLabel   = 256
)

// A flat optional BYTE_ARRAY page has the same physical encoding for binary
// and UTF-8. Decide the logical type at the footer, so a BLOB after any number
// of all-NULL groups is safe. Use parquet-go's page encodings and Thrift types
// directly to preserve positional order without a generated Go struct.
type parquetWriter struct {
	out        io.Writer
	encoder    *thrift.Encoder
	offset     int64
	names      []string
	cols       []parquetColumn
	rows, size int
	file       format.FileMetaData
}

type parquetColumn struct {
	seen, binary bool
	levels, data []byte
	nulls        int64
}

func newParquetWriter(out io.Writer, names []string) (*parquetWriter, error) {
	if len(names) == 0 || len(names) > parquetMaxColumns {
		return nil, fmt.Errorf("Parquet requires 1 to %d columns", parquetMaxColumns)
	}
	for i, name := range names {
		if !utf8.ValidString(name) || strings.TrimSpace(name) == "" || strings.ContainsRune(name, 0) || len(name) > parquetMaxLabel {
			return nil, fmt.Errorf("Parquet column %d requires a nonempty UTF-8 label without NUL, up to %d bytes", i+1, parquetMaxLabel)
		}
		for j, prev := range names[:i] {
			if strings.EqualFold(prev, name) {
				return nil, fmt.Errorf("duplicate Parquet labels in columns %d and %d, use unique aliases", j+1, i+1)
			}
		}
	}
	w := &parquetWriter{out: out, names: slices.Clone(names), cols: make([]parquetColumn, len(names))}
	w.encoder = thrift.NewEncoder(new(thrift.CompactProtocol).NewWriter(w))
	w.file = format.FileMetaData{Version: 1, CreatedBy: "lazydb", RowGroups: []format.RowGroup{}}
	_, err := w.Write([]byte("PAR1"))
	return w, err
}

// Track the exact page offsets and footer length without buffering the footer.
func (w *parquetWriter) Write(p []byte) (int, error) {
	n, err := w.out.Write(p)
	w.offset += int64(n)
	return n, err
}

func (w *parquetWriter) writeRows(ctx context.Context, batch *db.QueryResult) error {
	if !slices.Equal(batch.Columns, w.names) {
		return errors.New("Parquet columns changed during export")
	}
	for i, row := range batch.Rows {
		if err := ctx.Err(); err != nil {
			return err
		}
		n := w.file.NumRows + 1
		// Reserve a definition level and a PLAIN length per cell. Display
		// hex is an upper bound on the byte length of the decoded value.
		size := 5 * len(row)
		for _, value := range row {
			size += len(value)
		}
		if size > parquetGroupBytes {
			return fmt.Errorf("Parquet row %d exceeds the %d-byte row group budget", n, parquetGroupBytes)
		}
		if w.rows == parquetGroupRows || w.size+size > parquetGroupBytes {
			if err := w.flush(ctx); err != nil {
				return err
			}
		}
		for j, value := range row {
			col := &w.cols[j]
			if batch.IsNull(i, j) {
				col.levels = append(col.levels, 0)
				col.nulls++
				continue
			}
			isBinary := batch.IsBinary(i, j)
			if col.seen && col.binary != isBinary {
				return fmt.Errorf("Parquet row %d, column %d mixes binary and text values", n, j+1)
			}
			col.seen, col.binary = true, isBinary
			col.levels = append(col.levels, 1)
			if isBinary {
				b, err := batch.BinaryBytes(i, j)
				if err != nil {
					return fmt.Errorf("Parquet row %d, column %d: %w", n, j+1, err)
				}
				col.data = plain.AppendByteArray(col.data, b)
			} else {
				if !utf8.ValidString(value) {
					return fmt.Errorf("invalid UTF-8 in Parquet row %d, column %d", n, j+1)
				}
				col.data = plain.AppendByteArrayString(col.data, value)
			}
		}
		w.rows++
		w.size += size
		w.file.NumRows++
	}
	return nil
}

func (w *parquetWriter) flush(ctx context.Context) error {
	if w.rows == 0 {
		return nil
	}
	if len(w.file.RowGroups) >= parquetMaxChunks/len(w.cols) {
		return fmt.Errorf("Parquet exceeds %d column chunks, split the query into smaller results", parquetMaxChunks)
	}
	group := format.RowGroup{
		Columns:    make([]format.ColumnChunk, len(w.cols)),
		FileOffset: w.offset, NumRows: int64(w.rows), Ordinal: int16(len(w.file.RowGroups)),
	}
	for i := range w.cols {
		if err := ctx.Err(); err != nil {
			return err
		}
		col := &w.cols[i]
		start := w.offset
		if err := w.writePage(col); err != nil {
			return err
		}
		group.Columns[i].MetaData = format.ColumnMetaData{
			Type: format.ByteArray, Codec: format.Uncompressed,
			Encoding:     []format.Encoding{format.Plain, format.RLE},
			PathInSchema: w.names[i : i+1], NumValues: group.NumRows,
			DataPageOffset: start, TotalCompressedSize: w.offset - start, TotalUncompressedSize: w.offset - start,
			Statistics: format.Statistics{NullCount: col.nulls},
		}
		// Release buffers even when the next group has a different wide column.
		col.data, col.levels, col.nulls = nil, nil, 0
	}
	group.TotalByteSize = w.offset - group.FileOffset
	group.TotalCompressedSize = group.TotalByteSize
	w.file.RowGroups = append(w.file.RowGroups, group)
	w.rows, w.size = 0, 0
	return nil
}

// Each column chunk contains one uncompressed v1 data page. No repetition
// levels are needed for flat columns. The RLE definition levels have a
// four-byte length prefix and only non-NULL cells contribute PLAIN bytes.
func (w *parquetWriter) writePage(col *parquetColumn) error {
	levels, err := (&rle.Encoding{BitWidth: 1}).EncodeLevels(nil, col.levels)
	if err != nil {
		return err
	}
	size := int32(4 + len(levels) + len(col.data))
	header := format.PageHeader{
		Type: format.DataPage, CompressedPageSize: size, UncompressedPageSize: size,
		DataPageHeader: thrift.New(format.DataPageHeader{
			NumValues: int32(w.rows), Encoding: format.Plain,
			DefinitionLevelEncoding: format.RLE, RepetitionLevelEncoding: format.RLE,
			Statistics: format.Statistics{NullCount: col.nulls},
		}),
	}
	if err := w.encoder.Encode(&header); err != nil {
		return err
	}
	if _, err := w.Write(binary.LittleEndian.AppendUint32(nil, uint32(len(levels)))); err != nil {
		return err
	}
	if _, err := w.Write(levels); err != nil {
		return err
	}
	_, err = w.Write(col.data)
	return err
}

func (w *parquetWriter) finish(ctx context.Context, truncated bool) error {
	if err := w.flush(ctx); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	w.file.Schema = []format.SchemaElement{{Name: "result", NumChildren: thrift.New(int32(len(w.cols)))}}
	for i, col := range w.cols {
		field := format.SchemaElement{
			Name: w.names[i], Type: thrift.New(format.ByteArray), RepetitionType: thrift.New(format.Optional),
		}
		if !col.binary {
			field.ConvertedType = thrift.New(deprecated.UTF8)
			field.LogicalType.Value = &format.StringType{}
		}
		w.file.Schema = append(w.file.Schema, field)
	}
	w.file.KeyValueMetadata = []format.KeyValue{{Key: "lazydb.truncated", Value: strconv.FormatBool(truncated)}}
	start := w.offset
	if err := w.encoder.Encode(&w.file); err != nil {
		return err
	}
	length := binary.LittleEndian.AppendUint32(nil, uint32(w.offset-start))
	_, err := w.Write(append(length, "PAR1"...))
	return err
}
