package export

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lealencar/lazydb/internal/db"
	"github.com/parquet-go/parquet-go/encoding/thrift"
	"github.com/parquet-go/parquet-go/format"
)

func readParquet(t *testing.T, path string) (format.FileMetaData, []byte) {
	t.Helper()
	b := []byte(readReport(t, path))
	if len(b) < 12 || string(b[:4]) != "PAR1" || string(b[len(b)-4:]) != "PAR1" {
		t.Fatal("missing Parquet magic")
	}
	end := len(b) - 8
	start := end - int(binary.LittleEndian.Uint32(b[end:]))
	if start < 4 {
		t.Fatal("invalid footer length")
	}
	var file format.FileMetaData
	if err := thrift.Unmarshal(new(thrift.CompactProtocol), b[start:end], &file); err != nil {
		t.Fatal(err)
	}
	offset := int64(4)
	for i, group := range file.RowGroups {
		if group.FileOffset != offset || group.Ordinal != int16(i) || len(group.Columns) != len(file.Schema)-1 {
			t.Fatalf("invalid row group %d", i)
		}
		for j, chunk := range group.Columns {
			c := chunk.MetaData
			if c.DataPageOffset != offset || c.NumValues != group.NumRows || c.Type != format.ByteArray ||
				!slices.Equal(c.PathInSchema, []string{file.Schema[j+1].Name}) {
				t.Fatalf("invalid column chunk %d/%d", i, j)
			}
			offset += c.TotalCompressedSize
		}
		if offset-group.FileOffset != group.TotalByteSize {
			t.Fatalf("wrong byte count in group %d", i)
		}
	}
	if offset != int64(start) {
		t.Fatal("column chunks do not cover all page data")
	}
	return file, b[:start]
}

func TestParquetSchemaAndMask(t *testing.T) {
	mask, err := ParseMask([]string{"secret"})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "rows.parquet")
	const query = `SELECT x'00FF' AS payload, '9007199254740993.0100' AS "Total.€", x'70726976617465' AS secret
		UNION ALL SELECT x'30786666', '', NULL
		UNION ALL SELECT NULL, NULL, 'private'
		UNION ALL SELECT x'', 'unused', NULL`
	got, err := Report(t.Context(), demoBackend(t), query, Options{Parquet: path, Mask: mask, Limit: 3})
	if err != nil || got.RowCount != 3 || !got.Truncated || !slices.Equal(got.Files, []string{path}) {
		t.Fatalf("report: %+v, %v", got, err)
	}
	file, data := readParquet(t, path)
	if file.NumRows != 3 || len(file.RowGroups) != 1 || len(file.Schema) != 4 ||
		!slices.Equal(file.KeyValueMetadata, []format.KeyValue{{Key: "lazydb.truncated", Value: "true"}}) {
		t.Fatal("unexpected footer")
	}
	for i, name := range []string{"payload", "Total.€", "secret"} {
		field := file.Schema[i+1]
		_, isText := field.LogicalType.Value.(*format.StringType)
		if field.Name != name || isText != (i != 0) || field.Type != thrift.New(format.ByteArray) ||
			field.RepetitionType != thrift.New(format.Optional) || file.RowGroups[0].Columns[i].MetaData.Statistics.NullCount != 1 {
			t.Errorf("wrong type, name or NULL count for %s", name)
		}
	}
	if !bytes.Contains(data, []byte("\x02\x00\x00\x00\x00\xff\x04\x00\x00\x000xff")) ||
		!bytes.Contains(data, []byte("9007199254740993.0100")) || bytes.Count(data, []byte(redacted)) != 2 ||
		bytes.Contains(data, []byte("private")) || bytes.Contains(data, []byte("unused")) {
		t.Fatal("binary, decimal, masking or limit mismatch")
	}
}

func TestParquetBoundedGroups(t *testing.T) {
	path := filepath.Join(t.TempDir(), "groups.parquet")
	const query = `WITH RECURSIVE s(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM s WHERE i < %d)
		SELECT CASE WHEN i > %d THEN x'ff' END AS late FROM s`
	if _, err := Report(t.Context(), demoBackend(t), fmt.Sprintf(query, parquetGroupRows+1, parquetGroupRows), Options{Parquet: path}); err != nil {
		t.Fatal(err)
	}
	file, _ := readParquet(t, path)
	if len(file.RowGroups) != 2 || file.RowGroups[0].NumRows != parquetGroupRows || file.RowGroups[1].NumRows != 1 ||
		file.Schema[1].LogicalType.Value != nil || file.RowGroups[0].Columns[0].MetaData.Statistics.NullCount != parquetGroupRows {
		t.Fatal("late binary column or group row limit lost")
	}
	wide := strings.Repeat("a", parquetGroupBytes/2)
	path = filepath.Join(t.TempDir(), "wide.parquet")
	rows := &db.QueryResult{Columns: []string{"wide"}, Rows: [][]string{{wide}, {wide}}}
	if _, err := Snapshot(t.Context(), rows, Options{Parquet: path}); err != nil {
		t.Fatal(err)
	}
	file, _ = readParquet(t, path)
	if len(file.RowGroups) != 2 || file.RowGroups[0].NumRows != 1 || file.RowGroups[1].NumRows != 1 {
		t.Fatal("wide rows exceeded group byte budget")
	}
}

func TestParquetEmptyAndSharedQuery(t *testing.T) {
	b := demoBackend(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "empty.parquet")
	got, err := Report(t.Context(), b, "SELECT id FROM orders WHERE 0", Options{Parquet: path})
	if err != nil || got.Truncated || got.RowCount != 0 {
		t.Fatalf("empty result: %+v, %v", got, err)
	}
	file, _ := readParquet(t, path)
	if file.NumRows != 0 || len(file.RowGroups) != 0 || len(file.Schema) != 2 || file.Schema[1].Name != "id" {
		t.Fatal("lost empty schema")
	}
	opts := Options{CSV: filepath.Join(dir, "rows.csv"), Parquet: filepath.Join(dir, "rows.parquet")}
	got, err = Report(t.Context(), b, manyRows, opts)
	if err != nil || got.RowCount != 1025 || got.Truncated {
		t.Fatalf("shared query: %+v, %v", got, err)
	}
	file, pages := readParquet(t, opts.Parquet)
	if file.NumRows != 1025 {
		t.Fatal("lost rows across batches")
	}
	// Every execution of manyRows returns new random tokens.
	records, err := csv.NewReader(strings.NewReader(readReport(t, opts.CSV))).ReadAll()
	if err != nil || len(records) != got.RowCount+1 {
		t.Fatalf("CSV rows: %d, %v", len(records), err)
	}
	for _, record := range records[1:] {
		_, after, found := bytes.Cut(pages, []byte(record[1]))
		if !found {
			t.Fatal("CSV and Parquet tokens differ")
		}
		pages = after
	}
}

func TestParquetLimitsAndWriteErrors(t *testing.T) {
	for _, labels := range [][]string{{"a", "A"}, {""}, {"a\x00b"}, {"\xff"}, {strings.Repeat("a", parquetMaxLabel+1)}, make([]string, parquetMaxColumns+1)} {
		if _, err := newParquetWriter(io.Discard, labels); err == nil {
			t.Fatal("accepted unsupported labels")
		}
	}
	rows := &db.QueryResult{Columns: []string{"value"}, Rows: [][]string{{"ok"}}}
	w, err := newParquetWriter(io.Discard, rows.Columns)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.writeRows(t.Context(), rows); err != nil {
		t.Fatal(err)
	}
	w.file.RowGroups = make([]format.RowGroup, parquetMaxChunks)
	if err := w.finish(t.Context(), false); err == nil {
		t.Fatal("accepted unbounded footer")
	}
	w.file.RowGroups = nil
	w.out = failedWriter{}
	if err := w.finish(t.Context(), false); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("lost write error: %v", err)
	}
}

func TestParquetCleanup(t *testing.T) {
	dir := t.TempDir()
	opts := Options{CSV: filepath.Join(dir, "rows.csv"), HTML: filepath.Join(dir, "rows.html"), XLSX: filepath.Join(dir, "rows.xlsx"), Parquet: filepath.Join(dir, "rows.parquet")}
	b := demoBackend(t)
	for _, q := range []string{
		"SELECT 1 AS a, 2 AS a WHERE 0",
		"SELECT CAST(x'ff' AS TEXT) AS label",
		`WITH RECURSIVE s(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM s WHERE i<300)
			SELECT CASE WHEN i=300 THEN x'ff' ELSE 'private' END AS payload FROM s`,
	} {
		got, err := Report(t.Context(), b, q, opts)
		if err == nil || got.RowCount != 0 || len(got.Files) != 0 || strings.Contains(err.Error(), "private") {
			t.Fatalf("unexpected result: %+v, %v", got, err)
		}
		if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
			t.Fatal("left partial files", err)
		}
	}
	wide := &db.QueryResult{Columns: []string{"data"}, Rows: [][]string{{strings.Repeat("x", parquetGroupBytes)}}}
	if _, err := Snapshot(t.Context(), wide, Options{Parquet: opts.Parquet}); err == nil || !strings.Contains(err.Error(), "row 1") {
		t.Fatal("expected single-row budget error")
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	opts.Progress = func(int) { cancel() }
	if _, err := Report(ctx, b, manyRows, opts); !errors.Is(err, context.Canceled) {
		t.Fatal("expected cancellation", err)
	}
	if err := os.WriteFile(opts.Parquet, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Report(t.Context(), nil, "SELECT 1", opts); !errors.Is(err, fs.ErrExist) {
		t.Fatal("expected collision before query", err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 || readReport(t, opts.Parquet) != "keep" {
		t.Fatal("partial or overwritten files", err)
	}
}

// Read constants only, using the isolated databases opted in to the local matrix.
func TestParquetDriverTypes(t *testing.T) {
	const decimal = "12345678901234567890.123456789012345678"
	for _, tc := range []struct{ env, blob string }{
		{"LAZYDB_TEST_DSN", "decode('4142ff', 'hex')"},
		{"LAZYDB_TEST_MYSQL_DSN", "CAST(x'4142ff' AS BINARY(3))"},
		{"LAZYDB_TEST_MARIADB_DSN", "CAST(x'4142ff' AS BINARY(3))"},
		{"LAZYDB_TEST_SQLSERVER_DSN", "CAST(0x4142ff AS VARBINARY(3))"},
		{"LAZYDB_TEST_ORACLE_DSN", "HEXTORAW('4142ff')"},
	} {
		t.Run(tc.env, func(t *testing.T) {
			dsn := os.Getenv(tc.env)
			if dsn == "" {
				t.Skip("set " + tc.env + " to an isolated test database")
			}
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			b, err := db.Open(ctx, dsn, true)
			if err != nil {
				t.Fatal(err)
			}
			defer b.Close()
			q := "SELECT CAST(" + decimal + " AS DECIMAL(38,18)) AS amount, " + tc.blob + " AS payload"
			if b.Driver() == "oracle" {
				q += " FROM SYS.DUAL"
			}
			path := filepath.Join(t.TempDir(), "types.parquet")
			if _, err := Report(ctx, b, q, Options{Parquet: path}); err != nil {
				t.Fatal(err)
			}
			file, data := readParquet(t, path)
			if file.NumRows != 1 || len(file.Schema) != 3 || file.Schema[1].LogicalType.Value == nil || file.Schema[2].LogicalType.Value != nil ||
				!bytes.Contains(data, []byte(decimal)) || !bytes.HasSuffix(data, []byte("AB\xff")) {
				t.Fatal("lost decimal precision or binary value")
			}
		})
	}
}
