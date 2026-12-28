package rowdata

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/parquet-go/parquet-go"
	"github.com/parquet-go/parquet-go/compress"
)

func fixture(t testing.TB, data string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "rows")
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func openPages(t testing.TB, path, format string, limit int) *Pager {
	t.Helper()
	p, err := OpenPager(t.Context(), path, format, limit)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	return p
}

func readPage(t testing.TB, p *Pager, row int) Page {
	t.Helper()
	got, err := p.Read(t.Context(), row)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Data.Rows) > PageRows || got.Start > row {
		t.Fatalf("bad window at %d", got.Start)
	}
	return got
}

func TestTextPages(t *testing.T) {
	const n = PageRows*3 + 1
	for _, kind := range []string{"csv", "jsonl", "json", "envelope"} {
		t.Run(kind, func(t *testing.T) {
			var b strings.Builder
			b.WriteString("\ufeff")
			format := kind
			cols := []string{"id", "city", "empty"}
			switch kind {
			case "csv":
				b.WriteString("id,city,city\r\n")
				cols[2] = "city"
			case "json":
				b.WriteString("[\n")
			case "envelope":
				format = "json"
				b.WriteString(`{"columns":["id","city","city"],"rows":[`)
				cols[2] = "city"
			}
			for i := range n {
				if i > 0 && format == "json" {
					b.WriteString(",\n")
				}
				switch kind {
				case "csv":
					fmt.Fprintf(&b, "%d,\"東京, \"\"Belém\"\"\r\n↵\",\r\n", i)
				case "envelope":
					fmt.Fprintf(&b, `[%d,"東京, \"Belém\"\n↵",null]`, i)
				default:
					if i == 0 {
						b.WriteString(`{"id":0,"city":"東京, \"Belém\"\n↵","empty":null}`)
					} else {
						fmt.Fprintf(&b, `{"empty":null,"city":"東京, \"Belém\"\n↵","id":%d}`, i)
					}
					b.WriteString("\n\n")
				}
			}
			if kind == "json" {
				b.WriteString("]")
			} else if kind == "envelope" {
				fmt.Fprintf(&b, `],"truncated":true,"row_count":%d}`, n)
			}
			p := openPages(t, fixture(t, b.String()), format, 0)
			for i, target := range []int{0, PageRows, PageRows - 1, math.MaxInt, PageRows + 4, 0, n - 1} {
				page := readPage(t, p, target)
				if i == 0 && page.Total != -1 || i >= 3 && (page.Total != n || page.Data.Truncated != (kind == "envelope")) {
					t.Fatal(page)
				}
				r := min(target, n-1) - page.Start
				if !slices.Equal(page.Data.Columns, cols) || !slices.Equal(page.Data.Rows[r], []string{fmt.Sprint(min(target, n-1)), "東京, \"Belém\"\n↵", ""}) || page.Data.IsNull(r, 2) != (kind != "csv") {
					t.Fatal(target, page.Data.Rows[r])
				}
			}
		})
	}
}

func TestPageBounds(t *testing.T) {
	for _, n := range []int{0, 1, PageRows - 1, PageRows, PageRows + 1, 2 * PageRows} {
		for _, limit := range []int{0, 1, PageRows} {
			p := openPages(t, fixture(t, "x\n"+strings.Repeat("1\n", n)), "csv", limit)
			readPage(t, p, 0)
			page := readPage(t, p, math.MaxInt)
			truncated := limit > 0 && limit < n
			want := n
			if truncated {
				want = limit
			}
			if page.Total != want || page.Start+len(page.Data.Rows) != want || page.Data.Truncated != truncated {
				t.Fatal(n, limit, page)
			}
		}
	}
	raw := strings.Repeat("é", MaxRecordBytes/3)
	p := openPages(t, fixture(t, "x\n"+strings.Repeat(raw+"\n", 7)), "csv", 0)
	for _, i := range []int{0, 4, 3, 6} {
		page := readPage(t, p, i)
		if len(page.Data.Rows) > 4 || page.Data.Rows[i-page.Start][0] != raw {
			t.Fatal("wide row lost")
		}
	}
}

func TestPageFailure(t *testing.T) {
	for _, tc := range []struct{ format, raw, want string }{
		{"csv", "name\n\"private", "CSV"},
		{"csv", "x\n" + strings.Repeat(",", MaxColumns), "columns"},
		{"csv", "x\n" + strings.Repeat("a", MaxRecordBytes+5), "exceeds"},
		{"jsonl", "{\"id\":1}\n{\"private\":0}", "field"},
		{"jsonl", `{"x":"private"} {}`, "one JSON"},
		{"json", `{"columns":["x"],"rows":[],"row_count":1}`, "row_count"},
		{"json", `{"columns":["x"],"rows":[[1,2]]}`, "width"},
		{"json", `{"rows":[],"columns":["x"]}`, "before rows"},
		{"json", `[{"x":"` + strings.Repeat("a", MaxRecordBytes+1), "exceeds"},
		{"json", "[{\"x\":\"\xff\"}]", "UTF-8"},
		{"json", `[{"x":[] }]`, "scalar"},
		{"json", `[{"x":1},]`, "object"},
		{"parquet", "private", "Parquet"},
	} {
		p, err := OpenPager(t.Context(), fixture(t, tc.raw), tc.format, 0)
		if err == nil {
			_, err = p.Read(t.Context(), 0)
			p.Close()
		}
		if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "private") {
			t.Errorf("%s: expected %s, got %v", tc.format, tc.want, err)
		}
	}
}

func TestLargePageLazyCancelAndChange(t *testing.T) {
	path := generateCSV(t, 150000)
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprintln(f, "bad")
	f.Close()
	p := openPages(t, path, "csv", 0)
	page := readPage(t, p, 0)
	if p.info.Size() <= MaxBytes || len(page.Data.Rows) != PageRows || p.src.(*textPages).stream.pos > 1<<16 {
		t.Fatal("read past first page")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := p.Read(ctx, math.MaxInt); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := p.Read(t.Context(), math.MaxInt); err == nil || !strings.Contains(err.Error(), "150001") {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("id\n1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Read(t.Context(), 0); !errors.Is(err, errChanged) {
		t.Fatal(err)
	}
}

func TestParquetPages(t *testing.T) {
	type item struct {
		ID   uint64
		City *string `parquet:"city,optional,dict"`
		Blob []byte
	}
	const n = PageRows*4 + 1
	rows := make([]item, n)
	for i := range rows {
		rows[i] = item{math.MaxUint64 - uint64(i), new("Belém"), []byte{0, 255}}
		if i%2 == 0 {
			rows[i].City = nil
		}
	}
	path := filepath.Join(t.TempDir(), "test.parquet")
	if err := parquet.WriteFile(path, rows, parquet.MaxRowsPerRowGroup(175), parquet.Compression(&parquet.Snappy), parquet.KeyValueMetadata("lazydb.truncated", "true")); err != nil {
		t.Fatal(err)
	}
	p := openPages(t, path, "parquet", 0)
	for _, i := range []int{0, 130, n - 1, 175, 1, 359, 128, 200} {
		page := readPage(t, p, i)
		r := i - page.Start
		row := page.Data.Rows[r]
		if page.Total != n || !page.Data.Truncated || row[0] != fmt.Sprint(rows[i].ID) || row[2] != "0x00ff" || page.Data.IsNull(r, 1) != (i%2 == 0) || i%2 != 0 && row[1] != "Belém" {
			t.Fatal(i, row, page)
		}
	}
	nested := filepath.Join(t.TempDir(), "nested.parquet")
	if err := parquet.WriteFile(nested, []struct{ Items []int64 }{{[]int64{1, 2}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenPager(t.Context(), nested, "parquet", 0); err == nil || !strings.Contains(err.Error(), "flatten") {
		t.Fatal(err)
	}
}

func generateCSV(t testing.TB, n int) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "large.csv")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	b := bufio.NewWriter(f)
	fmt.Fprintln(b, "id,note")
	note := strings.Repeat("abc", 42)
	for i := range n {
		fmt.Fprintln(b, fmt.Sprint(i)+","+note)
	}
	if err = b.Flush(); err != nil {
		t.Fatal(err)
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func BenchmarkPagedCSV(b *testing.B) {
	for _, n := range []int{150000, 1500000} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			path := generateCSV(b, n)
			b.ResetTimer()
			for b.Loop() {
				p, err := OpenPager(b.Context(), path, "csv", 0)
				if err != nil {
					b.Fatal(err)
				}
				page := readPage(b, p, math.MaxInt)
				runtime.GC()
				var stats runtime.MemStats
				runtime.ReadMemStats(&stats)
				b.ReportMetric(float64(stats.HeapAlloc), "live-B")
				runtime.KeepAlive(page)
				if page.Total != n {
					b.Fatal(page.Total)
				}
				p.Close()
			}
		})
	}
}

func TestPageIndexBound(t *testing.T) {
	s := textPages{stride: PageRows, offsets: make([]int64, 1, maxOffsets)}
	for n := 1; n <= maxOffsets*3; n++ {
		s.row = n * PageRows
		s.offset = int64(3 * s.row)
		s.remember()
	}
	if len(s.offsets) > maxOffsets || cap(s.offsets) > maxOffsets || s.stride != PageRows*4 {
		t.Fatal("index did not compact")
	}
	for i, offset := range s.offsets {
		if offset != int64(3*i*s.stride) {
			t.Fatal("stale index", i, offset)
		}
	}
}

type cancelOnRead struct {
	io.ReaderAt
	cancel context.CancelFunc
}

func (r cancelOnRead) ReadAt(b []byte, pos int64) (int, error) {
	r.cancel()
	return r.ReaderAt.ReadAt(b, pos)
}

func TestCancelDuringRead(t *testing.T) {
	p := openPages(t, generateCSV(t, 300), "csv", 0)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	p.src.(*textPages).stream.file = cancelOnRead{p.file, cancel}
	if _, err := p.Read(ctx, 0); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	page := readPage(t, p, 0)
	if len(page.Data.Rows) != PageRows || page.Data.Rows[0][0] != "0" {
		t.Fatal("cursor lost after cancellation")
	}
}

func TestPageNumbersAndFileReplacement(t *testing.T) {
	const raw = `[{"v":90071992547409931234.00},{"v":-1.2e-90}]`
	path := fixture(t, raw)
	p := openPages(t, path, "json", 0)
	page := readPage(t, p, 0)
	if page.Data.Rows[0][0] != "90071992547409931234.00" || page.Data.Rows[1][0] != "-1.2e-90" {
		t.Fatal(page.Data.Rows)
	}
	other := path + "-new"
	if err := os.WriteFile(other, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(other, p.info.ModTime(), p.info.ModTime()); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(other, path); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(p.Check(), errChanged) {
		t.Fatal("same-size replacement was not detected")
	}
	for _, name := range []string{"", "-", "https://example.invalid/a", filepath.Dir(path)} {
		if _, err := OpenPager(t.Context(), name, "csv", 0); err == nil {
			t.Fatal("accepted non-file")
		}
	}
}

func TestParquetPageCodecs(t *testing.T) {
	type record struct {
		Name  string
		Count int64
		Valid bool
	}
	rows := make([]record, 201)
	for i := range rows {
		rows[i] = record{"abc", int64(i), true}
	}
	for _, codec := range []compress.Codec{&parquet.Gzip, &parquet.Zstd, &parquet.Snappy, &parquet.Uncompressed} {
		t.Run(codec.String(), func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "rows.parquet")
			if err := parquet.WriteFile(path, rows, parquet.Compression(codec), parquet.PageBufferSize(256)); err != nil {
				t.Fatal(err)
			}
			p := openPages(t, path, "parquet", 180)
			page := readPage(t, p, math.MaxInt)
			if page.Total != 180 || !page.Data.Truncated || !slices.Equal(page.Data.Rows[179-page.Start], []string{"abc", "179", "true"}) {
				t.Fatal(page)
			}
		})
	}
}
