package export

import (
	"archive/zip"
	"context"
	"encoding/csv"
	"encoding/xml"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lealencar/lazydb/internal/db"
)

type sheetCell struct {
	Ref     string  `xml:"r,attr"`
	Type    string  `xml:"t,attr"`
	Style   int     `xml:"s,attr"`
	Text    *string `xml:"is>t"`
	Value   *string `xml:"v"`
	Formula *string `xml:"f"`
}

type worksheet struct {
	Rows []struct {
		Cells []sheetCell `xml:"c"`
	} `xml:"sheetData>row"`
	Filter struct {
		Ref string `xml:"ref,attr"`
	} `xml:"autoFilter"`
	Pane struct {
		State string `xml:"state,attr"`
		Top   string `xml:"topLeftCell,attr"`
	} `xml:"sheetViews>sheetView>pane"`
	Links []struct{} `xml:"hyperlinks>hyperlink"`
}

// Inspect the actual OPC package independently of the writer. No application
// or optional test dependency is needed for the cross-platform test suite.
func inspectWorkbook(t *testing.T, path, name string) worksheet {
	t.Helper()
	z, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	read := func(path string, v any) {
		t.Helper()
		data, err := fs.ReadFile(z, path)
		if err != nil {
			t.Fatal(err)
		}
		if err := xml.Unmarshal(data, v); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
	}
	if len(z.File) != 6 {
		t.Fatalf("unexpected workbook parts: %d", len(z.File))
	}
	var types struct {
		Overrides []struct{} `xml:"Override"`
	}
	read("[Content_Types].xml", &types)
	if len(types.Overrides) != 3 {
		t.Fatal("missing content types")
	}
	for part, targets := range map[string][]string{
		"_rels/.rels":                {"xl/workbook.xml"},
		"xl/_rels/workbook.xml.rels": {"worksheets/sheet1.xml", "styles.xml"},
	} {
		var rels struct {
			Items []struct {
				Target string `xml:"Target,attr"`
				Mode   string `xml:"TargetMode,attr"`
			} `xml:"Relationship"`
		}
		read(part, &rels)
		if len(rels.Items) != len(targets) {
			t.Fatalf("%s: unexpected relationships: %+v", part, rels)
		}
		for i, item := range rels.Items {
			if item.Mode != "" || item.Target != targets[i] {
				t.Fatalf("%s: unexpected relationship: %+v", part, item)
			}
		}
	}
	var book struct {
		Sheets []struct {
			Name string `xml:"name,attr"`
			ID   string `xml:"http://schemas.openxmlformats.org/officeDocument/2006/relationships id,attr"`
		} `xml:"sheets>sheet"`
	}
	read("xl/workbook.xml", &book)
	if len(book.Sheets) != 1 || book.Sheets[0].Name != name || book.Sheets[0].ID != "rId1" {
		t.Fatalf("unexpected sheets: %+v", book)
	}
	var styles struct {
		Formats []struct {
			Font   int `xml:"fontId,attr"`
			Fill   int `xml:"fillId,attr"`
			Format int `xml:"numFmtId,attr"`
		} `xml:"cellXfs>xf"`
	}
	read("xl/styles.xml", &styles)
	if len(styles.Formats) != 4 || styles.Formats[1].Font == 0 || styles.Formats[1].Fill == 0 ||
		styles.Formats[2].Format != 49 || styles.Formats[3].Fill == 0 {
		t.Fatalf("unexpected styles: %+v", styles)
	}
	var sheet worksheet
	read("xl/worksheets/sheet1.xml", &sheet)
	if sheet.Pane.State != "frozen" || sheet.Pane.Top != "A2" || len(sheet.Links) != 0 {
		t.Fatal("expected a frozen header and no hyperlinks")
	}
	for i, row := range sheet.Rows {
		for _, cell := range row.Cells {
			if cell.Formula != nil {
				t.Fatalf("formula at %s", cell.Ref)
			}
			if cell.Style == 3 && i > 0 && cell.Text == nil && cell.Type == "" {
				continue // shaded blank for SQL NULL
			}
			if cell.Type != "inlineStr" || cell.Text == nil || i == 0 && cell.Style != 1 || i > 0 && cell.Style != 2 {
				t.Fatalf("unexpected text cell: %+v", cell)
			}
		}
	}
	return sheet
}

func TestXLSXLiteralCells(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.xlsx")
	data := &db.QueryResult{
		Columns: []string{"=1+1", "</t><f>0</f>", "id", "id", "", "formula", "url", "null", "empty", "text"},
		Rows: [][]string{
			{"  A & <B> \t\n𝄞  ", "0007", "12345678901234567890", "12.3400", "+1", "=1+2", "https://example.org", "hidden", "", "NULL"},
			{"-1", "@test", "_x000D_", "_x0041\r", "a\x00b\x1b", "\ufffe\uffff", "a\rb", "x", "y", "z"},
		},
		Nulls:     [][]bool{{false, false, false, false, false, false, false, true}},
		Truncated: true,
	}
	got, err := Snapshot(t.Context(), data, Options{XLSX: path})
	if err != nil || !got.Truncated || got.RowCount != 2 || !slices.Equal(got.Files, []string{path}) {
		t.Fatalf("snapshot: %+v, %v", got, err)
	}
	readReport(t, path) // also checks permissions
	sheet := inspectWorkbook(t, path, "Results (truncated)")
	if len(sheet.Rows) != 3 || sheet.Filter.Ref != "A1:J3" {
		t.Fatalf("wrong dimensions: %d rows, filter %s", len(sheet.Rows), sheet.Filter.Ref)
	}
	encoded := []string{"-1", "@test", "_x005F_x000D_", "_x005F_x0041_x000D_", "a_x0000_b_x001B_", "_xFFFE__xFFFF_", "a_x000D_b", "x", "y", "z"}
	for i, want := range [][]string{data.Columns, data.Rows[0], encoded} {
		cells := sheet.Rows[i].Cells
		if len(cells) != len(want) {
			t.Fatalf("row %d: %d cells", i, len(cells))
		}
		for j, cell := range cells {
			if i == 1 && j == 7 {
				if cell.Ref != "H2" || cell.Text != nil || cell.Style != 3 {
					t.Fatalf("expected blank NULL: %+v", cell)
				}
			} else if cell.Text == nil || *cell.Text != want[j] {
				t.Fatalf("unexpected text at %s, want %q", cell.Ref, want[j])
			}
		}
	}
}

func TestXLSXOneQueryAcrossFiles(t *testing.T) {
	dir := t.TempDir()
	opts := Options{CSV: filepath.Join(dir, "a.csv"), HTML: filepath.Join(dir, "a.html"), XLSX: filepath.Join(dir, "a.xlsx")}
	got, err := Report(t.Context(), demoBackend(t), manyRows, opts)
	if err != nil || got.RowCount != 1025 || got.Truncated || !slices.Equal(got.Files, []string{opts.CSV, opts.HTML, opts.XLSX}) {
		t.Fatalf("report: %+v, %v", got, err)
	}
	sheet := inspectWorkbook(t, opts.XLSX, "Results")
	records, err := csv.NewReader(strings.NewReader(readReport(t, opts.CSV))).ReadAll()
	if err != nil || len(records) != 1026 || len(sheet.Rows) != len(records) || sheet.Filter.Ref != "A1:B1026" {
		t.Fatalf("unexpected sheet or CSV dimensions: %v", err)
	}
	page := readReport(t, opts.HTML)
	for i, record := range records {
		cells := sheet.Rows[i].Cells
		if len(cells) != 2 || cells[0].Text == nil || cells[1].Text == nil || *cells[0].Text != record[0] || *cells[1].Text != record[1] {
			t.Fatalf("XLSX differs from CSV on row %d", i+1)
		}
		var ok bool
		if _, page, ok = strings.Cut(page, record[1]); !ok {
			t.Fatalf("HTML differs from CSV on row %d", i+1)
		}
	}
}

func TestXLSXLimitsAndWriteFailure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "wide.xlsx")
	_, err := Snapshot(t.Context(), &db.QueryResult{Columns: make([]string, 16384)}, Options{XLSX: path})
	if err != nil {
		t.Fatal(err)
	}
	sheet := inspectWorkbook(t, path, "Results")
	if len(sheet.Rows) != 1 || sheet.Filter.Ref != "A1:XFD1" || len(sheet.Rows[0].Cells) != 16384 ||
		sheet.Rows[0].Cells[26].Ref != "AA1" || sheet.Rows[0].Cells[16383].Ref != "XFD1" {
		t.Fatal("unexpected empty sheet or column addresses")
	}
	if _, err := newWorkbook(io.Discard, make([]string, 16385)); err == nil {
		t.Fatal("accepted more than 16384 columns")
	}
	book, err := newWorkbook(io.Discard, []string{"id", "note"})
	if err != nil {
		t.Fatal(err)
	}
	book.row = 1_048_575
	row := [][]string{{strings.Repeat("𝄞", 16383) + "a", strings.Repeat("\n", 253)}}
	if err := book.writeRows(row, nil); err != nil {
		t.Fatal(err)
	}
	if err := book.writeRows(row, nil); err == nil {
		t.Fatal("accepted data beyond the last spreadsheet row")
	}

	r, w := io.Pipe()
	r.Close()
	defer w.Close()
	book, err = newWorkbook(w, []string{"a"})
	if err == nil {
		err = book.finish(false)
	}
	if !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("lost ZIP write failure: %v", err)
	}
}

func TestXLSXProtectsAllFiles(t *testing.T) {
	dir := t.TempDir()
	opts := Options{CSV: filepath.Join(dir, "a.csv"), HTML: filepath.Join(dir, "a.html"), XLSX: filepath.Join(dir, "a.xlsx")}
	b := demoBackend(t)
	for _, query := range []string{
		"SELECT CAST(x'ff' AS TEXT)",
		"SELECT printf('%032768d', 1)",
		"SELECT * FROM no_such_table",
		"WITH RECURSIVE seq(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM seq WHERE i<300) SELECT CASE WHEN i=300 THEN printf('%032768d',i) ELSE i END FROM seq",
	} {
		got, err := Report(t.Context(), b, query, opts)
		if err == nil || got.RowCount != 0 || len(got.Files) != 0 {
			t.Fatalf("expected failure: %+v, %v", got, err)
		}
		if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
			t.Fatalf("partial files: %v, %v", entries, err)
		}
	}
	for _, value := range []string{"\xff", strings.Repeat("𝄞", 16384), strings.Repeat("\n", 254)} {
		_, err := Snapshot(t.Context(), &db.QueryResult{Columns: []string{value}}, Options{XLSX: opts.XLSX})
		if err == nil || errors.Is(err, fs.ErrExist) {
			t.Fatalf("invalid XLSX header: %v", err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	opts.Progress = func(int) { cancel() }
	if _, err := Report(ctx, b, manyRows, opts); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation: %v", err)
	}
	if err := os.WriteFile(opts.XLSX, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Report(t.Context(), nil, "SELECT 1", opts); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("existing XLSX: %v", err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 || readReport(t, opts.XLSX) != "keep" {
		t.Fatalf("partial or overwritten files: %v, %v", entries, err)
	}
}
