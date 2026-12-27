package export

import (
	"context"
	"encoding/csv"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/lealencar/lazydb/internal/db"
)

func demoBackend(t *testing.T) db.Backend {
	t.Helper()
	b, err := db.Open(t.Context(), db.DemoDSN, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(b.Close)
	return b
}

func readReport(t *testing.T, path string) string {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("%s permissions: %v", path, info.Mode())
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// A new execution generates different tokens. Both outputs must contain the
// same tokens, even across batch boundaries.
const manyRows = `WITH RECURSIVE seq(i) AS (
	SELECT 1 UNION ALL SELECT i + 1 FROM seq WHERE i < 1025
) SELECT i, hex(randomblob(16)) AS token FROM seq`

func TestReportStreamsOneQuery(t *testing.T) {
	dir := t.TempDir()
	opts := Options{CSV: filepath.Join(dir, "rows.csv"), HTML: filepath.Join(dir, "rows.html")}
	var counts []int
	opts.Progress = func(n int) { counts = append(counts, n) }
	got, err := Report(t.Context(), demoBackend(t), manyRows, opts)
	if err != nil {
		t.Fatal(err)
	}
	if got.RowCount != 1025 || got.Truncated || !slices.Equal(got.Files, []string{opts.CSV, opts.HTML}) {
		t.Fatalf("summary: %+v", got)
	}
	if len(counts) < 2 || !slices.IsSorted(counts) || counts[len(counts)-1] != got.RowCount {
		t.Fatalf("expected cumulative progress across batches, got %v", counts)
	}
	records, err := csv.NewReader(strings.NewReader(readReport(t, opts.CSV))).ReadAll()
	if err != nil || len(records) != got.RowCount+1 || !slices.Equal(records[0], []string{"i", "token"}) {
		t.Fatalf("CSV rows including header: %d, error: %v", len(records), err)
	}
	page := readReport(t, opts.HTML)
	if strings.Count(page, "<thead>") != 1 || strings.Count(page, "<tr>") != len(records) ||
		!strings.Contains(page, "1025 rows") || strings.Contains(page, "Truncated") {
		t.Fatal("unexpected HTML row count or repeated header")
	}
	for _, record := range records[1:] {
		var ok bool
		_, page, ok = strings.Cut(page, record[1])
		if !ok {
			t.Fatalf("row %s differs between HTML and CSV", record[0])
		}
	}
}

func TestReportEscapesHTMLPreservesCSV(t *testing.T) {
	dir := t.TempDir()
	opts := Options{
		CSV: filepath.Join(dir, "raw.csv"), HTML: filepath.Join(dir, "safe.html"),
		Title: `</title><script>"&'</script>`, Limit: 1,
	}
	const query = `/* private query */ SELECT '<img src="x">' AS "</th>", NULL AS n, 'NULL' AS n,
		'' AS empty, '\N' AS literal, '=1+2' AS formula FROM orders`
	got, err := Report(t.Context(), demoBackend(t), query, opts)
	if err != nil || got.RowCount != 1 || !got.Truncated {
		t.Fatalf("limited report: %+v, %v", got, err)
	}
	want := `"</th>","n","n","empty","literal","formula"
"<img src=""x"">",\N,"NULL","","\N","=1+2"
`
	if raw := readReport(t, opts.CSV); raw != want {
		t.Fatalf("raw CSV: %q", raw)
	}
	page := readReport(t, opts.HTML)
	const escapedTitle = "&lt;/title&gt;&lt;script&gt;&#34;&amp;&#39;&lt;/script&gt;"
	if strings.Count(page, escapedTitle) != 2 {
		t.Fatal("expected escaped title in both title and heading")
	}
	for _, want := range []string{"&lt;/th&gt;", "&lt;img src=&#34;x&#34;&gt;", "Truncated", "1 row</span>", "6 columns", "@media print"} {
		if !strings.Contains(page, want) {
			t.Errorf("HTML missing %q", want)
		}
	}
	for _, unwanted := range []string{"<script", "<img", "<link", "private query", db.DemoDSN, dir} {
		if strings.Contains(page, unwanted) {
			t.Errorf("HTML includes %q", unwanted)
		}
	}
}

func TestReportEmptyAndExactLimit(t *testing.T) {
	b := demoBackend(t)
	dir := t.TempDir()
	opts := Options{CSV: filepath.Join(dir, "rows"), HTML: filepath.Join(dir, "page")}
	got, err := Report(t.Context(), b, "SELECT id FROM orders WHERE 0", opts)
	if err != nil || got.RowCount != 0 || got.Truncated {
		t.Fatalf("empty report: %+v, %v", got, err)
	}
	if raw := readReport(t, opts.CSV); raw != "\"id\"\n" {
		t.Fatalf("empty CSV: %q", raw)
	}
	if page := readReport(t, opts.HTML); !strings.Contains(page, ">id</th>") || !strings.Contains(page, "0 rows") {
		t.Fatal("empty HTML lost the column header or count")
	}

	path := filepath.Join(dir, "exact")
	got, err = Report(t.Context(), b, "SELECT 1 AS id", Options{HTML: path, Limit: 1})
	if err != nil || got.RowCount != 1 || got.Truncated || !slices.Equal(got.Files, []string{path}) ||
		strings.Contains(readReport(t, path), "Truncated") {
		t.Fatalf("exact limit: %+v, %v", got, err)
	}

	path = filepath.Join(dir, "raw")
	got, err = Report(t.Context(), b, "SELECT CAST(x'ff' AS TEXT) AS raw", Options{CSV: path})
	if err != nil || !slices.Equal(got.Files, []string{path}) || readReport(t, path) != "\"raw\"\n\"\xff\"\n" {
		t.Fatalf("raw bytes in CSV: %+v, %v", got, err)
	}
}

func TestReportFailureCleanup(t *testing.T) {
	b := demoBackend(t)
	dir := t.TempDir()
	opts := Options{CSV: filepath.Join(dir, "rows"), HTML: filepath.Join(dir, "page")}
	for _, tc := range []struct {
		query string
		opts  Options
	}{
		{"SELECT 1", Options{}},
		{"SELECT 1", Options{CSV: opts.CSV, Limit: -1}},
		{"SELECT 1", Options{HTML: opts.HTML, Title: "\xff"}},
		{"SELECT 1", Options{CSV: opts.CSV, HTML: opts.CSV}},
		{"SELECT 1", Options{CSV: opts.CSV, HTML: filepath.Join(dir, "missing", "page")}},
		{"SELECT * FROM no_such_table", opts},
		{"SELECT CAST(x'ff' AS TEXT)", opts},
	} {
		got, err := Report(t.Context(), b, tc.query, tc.opts)
		if err == nil || len(got.Files) != 0 {
			t.Fatalf("%q %+v: unexpected report %+v, %v", tc.query, tc.opts, got, err)
		}
		if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
			t.Fatalf("left partial files: %v, %v", entries, err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	opts.Progress = func(int) {
		for _, path := range []string{opts.CSV, opts.HTML} {
			if readReport(t, path) == "" {
				t.Errorf("progress before writing %s", path)
			}
		}
		cancel()
	}
	got, err := Report(ctx, b, manyRows, opts)
	if !errors.Is(err, context.Canceled) || len(got.Files) != 0 || got.RowCount != 0 {
		t.Fatalf("cancelled report: %+v, %v", got, err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatalf("cancelled report left files: %v, %v", entries, err)
	}
}

func TestReportProtectsExistingPaths(t *testing.T) {
	dir := t.TempDir()
	first, second := filepath.Join(dir, "new"), filepath.Join(dir, "saved")
	if err := os.WriteFile(second, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	// A nil backend makes any attempt to query before reserving both paths fail.
	for _, opts := range []Options{{CSV: first, HTML: second}, {CSV: second, HTML: first}} {
		if _, err := Report(t.Context(), nil, "SELECT 1", opts); !errors.Is(err, fs.ErrExist) {
			t.Fatalf("expected collision, got %v", err)
		}
		if _, err := os.Stat(first); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("unexpected new path: %v", err)
		}
		if readReport(t, second) != "keep" {
			t.Fatal("overwrote an existing file")
		}
	}
}

func TestReportCancellationPreservesReplacement(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("cannot unlink an open file on Windows")
	}
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	opts := Options{CSV: filepath.Join(dir, "rows"), HTML: filepath.Join(dir, "page")}
	opts.Progress = func(int) {
		if err := os.Remove(opts.CSV); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(opts.CSV, []byte("replacement"), 0o600); err != nil {
			t.Fatal(err)
		}
		cancel()
	}
	if _, err := Report(ctx, demoBackend(t), "SELECT 1", opts); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation, got %v", err)
	}
	if readReport(t, opts.CSV) != "replacement" {
		t.Fatal("changed replacement file")
	}
	if _, err := os.Stat(opts.HTML); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("unexpected partial HTML: %v", err)
	}
}
