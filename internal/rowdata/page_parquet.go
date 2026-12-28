package rowdata

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"unicode/utf8"

	"github.com/klauspost/compress/snappy"
	"github.com/klauspost/compress/zstd"
	"github.com/parquet-go/parquet-go"
	"github.com/parquet-go/parquet-go/compress"
	"github.com/parquet-go/parquet-go/encoding/thrift"
	"github.com/parquet-go/parquet-go/format"
)

var badParquet = errors.New("invalid or unsupported Parquet file, use an unencrypted file with flat scalar columns")

type parquetPages struct {
	ctx            context.Context
	input          io.ReaderAt
	file           *parquet.File
	ends           []int
	group          int
	rows           parquet.Rows
	buffer         [1]parquet.Row
	text, unsigned []bool
}

// The library reads synchronously through this adapter. Seeking within a
// group can decode several pages even for a single requested row.
func (s *parquetPages) ReadAt(b []byte, off int64) (int, error) {
	if err := s.ctx.Err(); err != nil {
		return 0, err
	}
	return s.input.ReadAt(b, off)
}

func (p *Pager) openParquet(ctx context.Context) error {
	size := p.info.Size()
	var trailer [8]byte
	if _, err := p.file.ReadAt(trailer[:], size-8); err != nil || string(trailer[4:]) != "PAR1" {
		return badParquet
	}
	length := int64(binary.LittleEndian.Uint32(trailer[:]))
	if length > 8<<20 {
		return errors.New("Parquet footer exceeds 8 MiB, split the file")
	}
	s := &parquetPages{ctx: ctx, input: p.file, group: -1}
	// Check dimensions before parquet-go reserves its column × group arrays.
	// Skip the contents of each Thrift struct during this first pass.
	var shape struct {
		Schema []struct{} `thrift:"2,required"`
		Groups []struct{} `thrift:"4,required"`
	}
	footer := io.NewSectionReader(s, size-length-8, length)
	reader := new(thrift.CompactProtocol).NewReader(bufio.NewReader(footer))
	if err := thrift.NewDecoder(reader).Decode(&shape); err != nil || len(shape.Schema) < 2 {
		return badParquet
	}
	if n := len(shape.Schema) - 1; n > MaxColumns || len(shape.Groups) > 65536/n {
		return errors.New("split Parquet into files of at most 256 flat columns and 65536 column chunks")
	}
	f, err := parquet.OpenFile(s, size, parquet.SkipBloomFilters(true), parquet.SkipPageIndex(true),
		parquet.FileCompressionCodecs(pageCodec{&parquet.Snappy}, pageCodec{&parquet.Zstd}, pageCodec{&parquet.Gzip}))
	if err != nil || f.NumRows() < 0 {
		return badParquet
	}
	s.file, p.src = f, s
	cols := f.Root().Columns()
	if len(cols) == 0 {
		return badParquet
	}
	for i, c := range cols {
		if !c.Leaf() || c.Repeated() {
			return fmt.Errorf("flatten nested or repeated Parquet column %d before browsing", i+1)
		}
		if !utf8.ValidString(c.Name()) || len(c.Name()) > MaxLabelBytes {
			return fmt.Errorf("Parquet column %d needs a UTF-8 label up to %d bytes", i+1, MaxLabelBytes)
		}
		kind := c.Type().Kind()
		text, unsigned := false, false
		if t := c.Type().LogicalType(); t != nil {
			switch v := t.Value.(type) {
			case *format.StringType:
				text = true
			case *format.IntType:
				unsigned = !v.IsSigned
			default:
				return fmt.Errorf("unsupported Parquet type %s in column %d, cast to STRING before browsing", t.String(), i+1)
			}
		}
		if kind == parquet.Int96 || kind == parquet.FixedLenByteArray {
			return fmt.Errorf("unsupported Parquet type %s in column %d, cast to STRING before browsing", kind, i+1)
		}
		s.text = append(s.text, text)
		s.unsigned = append(s.unsigned, unsigned)
		p.columns = append(p.columns, c.Name())
	}
	p.total = 0
	for _, g := range f.RowGroups() {
		if g.NumRows() < 0 || g.NumRows() > f.NumRows()-int64(p.total) {
			return badParquet
		}
		p.total += int(g.NumRows())
		s.ends = append(s.ends, p.total)
	}
	if int64(p.total) != f.NumRows() {
		return badParquet
	}
	flag, _ := f.Lookup("lazydb.truncated")
	p.truncated = flag == "true"
	if p.limit > 0 && p.total > p.limit {
		p.total, p.truncated = p.limit, true
	}
	return nil
}

func (s *parquetPages) close() {
	if s.rows != nil {
		s.rows.Close()
		s.rows = nil
	}
}

func (s *parquetPages) seek(ctx context.Context, start int) (int, error) {
	s.ctx = ctx
	if s.rows != nil && start < s.ends[s.group] {
		begin := s.ends[s.group] - int(s.file.RowGroups()[s.group].NumRows())
		if start < begin {
			s.close()
		} else if err := s.rows.SeekToRow(int64(start - begin)); err != nil {
			s.close()
			return 0, badParquet
		}
	}
	return start, nil
}

func (s *parquetPages) next(row int) ([]string, []bool, error) {
	if s.rows == nil || row >= s.ends[s.group] {
		s.close()
		i := sort.SearchInts(s.ends, row+1)
		if i == len(s.ends) {
			return nil, nil, badParquet
		}
		if err := s.checkGroup(i); err != nil {
			return nil, nil, err
		}
		g := s.file.RowGroups()[i]
		s.group, s.rows = i, g.Rows()
		if err := s.rows.SeekToRow(g.NumRows() - int64(s.ends[i]-row)); err != nil {
			s.close()
			return nil, nil, badParquet
		}
	}
	n, err := s.rows.ReadRows(s.buffer[:])
	if n != 1 || err != nil && err != io.EOF || len(s.buffer[0]) != len(s.text) {
		s.close()
		return nil, nil, badParquet
	}
	values := make([]string, len(s.text))
	nulls := make([]bool, len(s.text))
	size := 0
	for i, v := range s.buffer[0] {
		if v.Column() != i {
			return nil, nil, badParquet
		}
		switch {
		case v.IsNull():
			nulls[i] = true
		case v.Kind() == parquet.ByteArray:
			b := v.ByteArray()
			if len(b) > MaxRecordBytes {
				return nil, nil, errors.New("Parquet value exceeds 1 MiB, shorten it before browsing")
			}
			if s.text[i] {
				if !utf8.Valid(b) {
					return nil, nil, fmt.Errorf("invalid UTF-8 in Parquet column %d", i+1)
				}
				values[i] = string(b)
			} else {
				values[i] = "0x" + hex.EncodeToString(b)
			}
		case s.unsigned[i] && v.Kind() == parquet.Int32:
			values[i] = strconv.FormatUint(uint64(v.Uint32()), 10)
		case s.unsigned[i]:
			values[i] = strconv.FormatUint(v.Uint64(), 10)
		default:
			values[i] = v.String()
		}
		size += len(values[i])
		if size > MaxRecordBytes {
			return nil, nil, errors.New("Parquet row exceeds 1 MiB, shorten it before browsing")
		}
	}
	return values, nulls, nil
}

// Inspect only page headers in the group being entered. Row readers keep
// one decoded page and possibly a dictionary per column. Check their sizes
// before asking the codec to allocate, independently of the footer counts.
func (s *parquetPages) checkGroup(i int) error {
	g := &s.file.Metadata().RowGroups[i]
	var budget int64
	for _, chunk := range g.Columns {
		c := chunk.MetaData
		switch c.Codec {
		case format.Uncompressed, format.Snappy, format.Zstd, format.Gzip:
		default:
			return errors.New("unsupported Parquet compression, use uncompressed, Snappy, Zstandard or gzip")
		}
		off := c.DataPageOffset
		if c.DictionaryPageOffset != 0 {
			off = c.DictionaryPageOffset
		}
		if chunk.FilePath != "" || c.NumValues != g.NumRows || off < 4 || c.TotalCompressedSize <= 0 || c.TotalCompressedSize > s.file.Size()-off {
			return badParquet
		}
		end := off + c.TotalCompressedSize
		var peak, dict, rows int64
		dataStart := false
		for off < end {
			if err := s.ctx.Err(); err != nil {
				return err
			}
			if off == c.DataPageOffset {
				dataStart = true
			}
			buf := bufio.NewReader(io.NewSectionReader(s, off, min(end-off, 1<<20)))
			r := new(thrift.CompactProtocol).NewReader(buf)
			var h format.PageHeader
			if err := thrift.NewDecoder(r).Decode(&h); err != nil || h.CompressedPageSize < 0 || h.UncompressedPageSize < 0 {
				return badParquet
			}
			off += int64(r.BytesRead()) + int64(h.CompressedPageSize)
			var count int32
			switch h.Type {
			case format.DataPage:
				count = h.DataPageHeader.V.NumValues
			case format.DataPageV2:
				count = h.DataPageHeaderV2.V.NumValues
			case format.DictionaryPage:
				count = h.DictionaryPageHeader.V.NumValues
			default:
				return badParquet
			}
			if count < 0 || off > end {
				return badParquet
			}
			cost := int64(max(h.CompressedPageSize, h.UncompressedPageSize)) + 8*int64(count)
			if h.Type == format.DictionaryPage {
				dict += cost
			} else {
				peak = max(peak, cost)
				rows += int64(count)
			}
			if cost > 32<<20 || budget+dict+peak > 128<<20 {
				return errors.New("Parquet page budget exceeded, rewrite with smaller pages or fewer columns")
			}
		}
		if rows != c.NumValues || !dataStart {
			return badParquet
		}
		budget += dict + peak
	}
	return nil
}

// Limit decompression to the preflighted page size. The default codecs can
// grow their destination when a compressed stream disagrees with its header.
type pageCodec struct{ compress.Codec }

func (c pageCodec) Decode(dst, src []byte) ([]byte, error) {
	switch c.CompressionCodec() {
	case format.Snappy:
		if n, err := snappy.DecodedLen(src); err == nil && n <= len(dst) {
			return snappy.Decode(dst, src)
		}
	case format.Zstd:
		d, err := zstd.NewReader(nil, zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxMemory(32<<20), zstd.WithDecodeAllCapLimit(true))
		if err != nil {
			return nil, err
		}
		defer d.Close()
		return d.DecodeAll(src, dst[:0:len(dst)])
	case format.Gzip:
		d, err := gzip.NewReader(bytes.NewReader(src))
		if err != nil {
			return nil, err
		}
		defer d.Close()
		n := 0
		for n < len(dst) {
			read, err := d.Read(dst[n:])
			n += read
			if err == io.EOF {
				return dst[:n], nil
			}
			if err != nil {
				return nil, err
			}
		}
		if _, err = d.Read(make([]byte, 1)); err == io.EOF {
			return dst, nil
		}
	}
	return nil, badParquet
}
