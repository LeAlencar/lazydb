package export

import (
	"bufio"
	"context"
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

	"github.com/lealencar/lazydb/internal/db"
	"github.com/ledongthuc/pdf"
)

// Read actual PDF objects and the embedded font's character map with a
// separate parser. No system PDF tools or fonts are needed for these tests.
func pdfPages(t *testing.T, path string) []string {
	t.Helper()
	raw := readReport(t, path)
	reader, err := pdf.NewReader(strings.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatal(err)
	}
	pages := make([]string, reader.NumPage())
	for i := range pages {
		page := reader.Page(i + 1)
		text, err := page.GetPlainText(nil)
		if err != nil || !strings.Contains(text, fmt.Sprintf("Page %d of %d", i+1, len(pages))) {
			t.Fatalf("page %d: %v, %q", i+1, err, text)
		}
		pages[i] = text
	}
	return pages
}

func TestPDFReportMatchesMaskedCSV(t *testing.T) {
	dir := t.TempDir()
	mask, err := ParseMask([]string{"private"})
	if err != nil {
		t.Fatal(err)
	}
	opts := Options{Mask: mask, PDF: filepath.Join(dir, "report.pdf"), CSV: filepath.Join(dir, "rows.csv"), Title: "Belém (Ω)", Limit: 270}
	// Random unmasked tokens must match across output files and batches.
	query := strings.Replace(manyRows, "AS token", "AS token, 'hidden' AS private", 1)
	got, err := Report(t.Context(), demoBackend(t), query, opts)
	if err != nil || got.RowCount != opts.Limit || !got.Truncated || !slices.Equal(got.Files, []string{opts.CSV, opts.PDF}) {
		t.Fatalf("report: %+v, %v", got, err)
	}
	records, err := csv.NewReader(strings.NewReader(readReport(t, opts.CSV))).ReadAll()
	if err != nil || len(records) != got.RowCount+1 {
		t.Fatal("unexpected CSV", err)
	}
	pages := pdfPages(t, opts.PDF)
	if len(pages) < 2 {
		t.Fatal("expected multiple pages")
	}
	n := 0
	for _, page := range pages {
		_, table, ok := strings.Cut(page, "Row\n"+strings.Join(records[0], "\n")+"\n")
		if !ok || !strings.Contains(page, opts.Title) || !strings.Contains(page, "Truncated.") || strings.Contains(page, "hidden") {
			t.Fatalf("missing header, truncation or masking: %q", page)
		}
		table, _, ok = strings.Cut(table, "270 rows  ·  3 columns")
		if !ok || table == "" {
			t.Fatalf("missing count or data: %q", page)
		}
		for table != "" {
			n++
			if n >= len(records) || records[n][2] != redacted {
				t.Fatalf("unexpected row %d", n)
			}
			table, ok = strings.CutPrefix(table, fmt.Sprintf("%d\n%s\n", n, strings.Join(records[n], "\n")))
			if !ok {
				t.Fatalf("PDF and masked CSV differ on row %d", n)
			}
		}
	}
	if n != got.RowCount {
		t.Fatalf("extracted %d rows", n)
	}
}

func TestPDFLiteralTextAndNulls(t *testing.T) {
	path := filepath.Join(t.TempDir(), "literal.pdf")
	mask, err := ParseMask([]string{"private"})
	if err != nil {
		t.Fatal(err)
	}
	data := &db.QueryResult{
		Columns: []string{"label (x)", "note", "private", "PRIVATE"},
		Rows: [][]string{
			{"São Paulo Δ Ж", ") Tj ET (\\{nb}\r\n東京🎵\n\x1b", strings.Repeat("hidden", maxPDFBytes), "hidden"},
			{"", "NULL", "hidden", "hidden"},
		},
		Nulls:     [][]bool{nil, {false, false, true, false}},
		Truncated: true,
	}
	opts := Options{PDF: path, Mask: mask, Title: "Sales ) \\ ( {nb}"}
	got, err := Snapshot(t.Context(), data, opts)
	if err != nil || !got.Truncated {
		t.Fatal(got, err)
	}
	pages := pdfPages(t, path)
	if len(pages) != 1 {
		t.Fatalf("got %d pages", len(pages))
	}
	for _, want := range []string{opts.Title, "label (x)", "São Paulo Δ Ж", ") Tj ET (\\{nb}\n[U+6771][U+4EAC][U+1F3B5]\n[U+001B]", "SQL NULL", "Truncated."} {
		if !strings.Contains(pages[0], want) {
			t.Errorf("missing %q in %q", want, pages[0])
		}
	}
	if strings.Contains(pages[0], "hidden") || strings.Count(pages[0], redacted) != 3 {
		t.Fatal("duplicate masked labels or NULLs exposed")
	}
}

func TestPDFWideAndLong(t *testing.T) {
	path := filepath.Join(t.TempDir(), "wide.pdf")
	long := strings.Repeat("Ж", 2400)
	data := &db.QueryResult{Columns: []string{"first", "b", "c", "d", "e", "sixth", "seventh", "last"}}
	for i := 1; i <= 45; i++ {
		data.Rows = append(data.Rows, []string{fmt.Sprintf("left-%d", i), "", "", "", "", "", fmt.Sprintf("right-%d", i), "end"})
	}
	data.Rows[1][1] = long + "\nfinished"
	got, err := Snapshot(t.Context(), data, Options{PDF: path})
	if err != nil || got.Truncated {
		t.Fatal(got, err)
	}
	pages := pdfPages(t, path)
	all := strings.Join(pages, "\n")
	if strings.Count(all, "Ж") != 2400 || !strings.Contains(all, "finished") || !strings.Contains(all, "2+") || strings.Contains(all, "Truncated") {
		t.Fatal("lost or truncated a long cell")
	}
	for _, page := range pages {
		if !(strings.Contains(page, "Columns 1-6 of 8") && strings.Contains(page, "first\nb\nc\nd\ne\nsixth") ||
			strings.Contains(page, "Columns 7-8 of 8") && strings.Contains(page, "seventh\nlast")) {
			t.Fatalf("missing repeated column labels: %q", page)
		}
	}
	for i := 1; i <= len(data.Rows); i++ {
		for _, side := range []string{"left", "right"} {
			if strings.Count(all, fmt.Sprintf("\n%d\n%s-%d\n", i, side, i)) != 1 {
				t.Fatalf("lost or duplicated %s side of row %d", side, i)
			}
		}
	}
}

func TestPDFEmptyAndWriteFailure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "empty.pdf")
	got, err := Report(t.Context(), demoBackend(t), "SELECT id FROM orders WHERE 0", Options{PDF: path})
	if err != nil || got.RowCount != 0 || got.Truncated {
		t.Fatal(got, err)
	}
	pages := pdfPages(t, path)
	if len(pages) != 1 || !strings.Contains(pages[0], "Query results") || !strings.Contains(pages[0], "Row\nid\n0 rows") {
		t.Fatalf("empty report: %q", pages)
	}
	for _, size := range []int{4096, 1 << 20} {
		doc, err := newPDF("", []string{"id"})
		if err != nil {
			t.Fatal(err)
		}
		r, w := io.Pipe()
		r.Close()
		err = doc.finish(t.Context(), bufio.NewWriterSize(w, size), Summary{})
		w.Close()
		if !errors.Is(err, io.ErrClosedPipe) {
			t.Fatalf("lost write/flush error: %v", err)
		}
	}
}

func TestPDFLimitsAndCleanup(t *testing.T) {
	dir := t.TempDir()
	opts := Options{CSV: filepath.Join(dir, "rows.csv"), PDF: filepath.Join(dir, "report.pdf"), HTML: filepath.Join(dir, "table.html")}
	for _, data := range []*db.QueryResult{
		{Columns: make([]string, maxPDFColumns+1)},
		{Columns: []string{"\xff"}},
		{Columns: []string{strings.Repeat("header\n", 7)}},
		{Columns: []string{"a"}, Rows: [][]string{{"\xff"}}},
		{Columns: []string{"a"}, Rows: [][]string{{"private" + strings.Repeat("x", maxPDFBytes)}}},
		// Stay within the byte limit but exceed the page limit with blank lines.
		{Columns: []string{"a"}, Rows: [][]string{{strings.Repeat("\n", maxPDFBytes)}}},
	} {
		got, err := Snapshot(t.Context(), data, opts)
		if err == nil || strings.Contains(err.Error(), "private") || len(got.Files) != 0 || got.RowCount != 0 {
			t.Fatalf("invalid PDF data: %+v, %v", got, err)
		}
		if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
			t.Fatalf("left partial files: %v, %v", entries, err)
		}
	}
	if _, err := newPDF("one\ntwo\nthree", []string{"id"}); err == nil {
		t.Fatal("accepted a title that exceeds the layout")
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	opts.Progress = func(int) { cancel() }
	if _, err := Report(ctx, demoBackend(t), manyRows, opts); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation: %v", err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatalf("cancelled PDF left partial files: %v, %v", entries, err)
	}
	if err := os.WriteFile(opts.PDF, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Report(t.Context(), nil, "SELECT 1", opts); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("expected collision: %v", err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 || readReport(t, opts.PDF) != "keep" {
		t.Fatalf("partial or overwritten files: %v, %v", entries, err)
	}
}
