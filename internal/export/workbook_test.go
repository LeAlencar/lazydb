package export

import (
	"archive/zip"
	"context"
	"encoding/xml"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lealencar/lazydb/internal/db"
)

func testSheet(name string, columns []string, rows ...[]string) Sheet {
	return Sheet{
		Name: name,
		Read: func(context.Context) (*db.QueryResult, error) {
			return &db.QueryResult{Columns: columns, Rows: rows}, nil
		},
	}
}

func TestWorkbookSheets(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.xlsx")
	const first = `O'Brien & "Sales" <1>`
	types := map[string]string{"amount": "number", "date": "date", "paid": "boolean"}
	sheets := []Sheet{
		{Name: first, Types: types, Read: func(context.Context) (*db.QueryResult, error) {
			return &db.QueryResult{
				Columns: []string{"id", "amount", "date", "paid", "exact", "=formula", "text"},
				Rows: [][]string{
					{"0007", "-1.25", "2024-02-29", "true", "12345678901234567890", "=1+2", ""},
					{"  008  ", "", "", "0", "12.3400", "@SUM(A1)", "ignored"},
				},
				Nulls:     [][]bool{nil, {false, true, true, false, false, false, true}},
				Truncated: true,
			}, nil
		}},
		testSheet("Empty", []string{"date"}),
		testSheet("A", []string{"paid", "date", "amount"}, []string{"false", "1900-01-01", "+12.3400"}),
	}
	result, err := Workbook(t.Context(), path, sheets)
	if err != nil || !result.Truncated || result.RowCount != 3 || !slices.Equal(result.Files, []string{path}) ||
		!slices.Equal(result.Sheets, []SheetSummary{{first, 2, true}, {"Empty", 0, false}, {"A", 1, false}}) {
		t.Fatalf("bad receipt: %+v, %v", result, err)
	}
	readReport(t, path) // also checks permissions
	// Follow each sheet's relationship in workbook order, independently of
	// the part names and ZIP entry order chosen by the writer.
	z, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	read := func(path string, into any) {
		t.Helper()
		raw, err := fs.ReadFile(z, path)
		if err != nil {
			t.Fatal(err)
		}
		if err := xml.Unmarshal(raw, into); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
	}
	var book struct {
		Sheets []struct {
			Name string `xml:"name,attr"`
			ID   string `xml:"http://schemas.openxmlformats.org/officeDocument/2006/relationships id,attr"`
		} `xml:"sheets>sheet"`
	}
	var rels struct {
		Items []struct {
			ID     string `xml:"Id,attr"`
			Target string `xml:"Target,attr"`
		} `xml:"Relationship"`
	}
	var styles struct {
		Formats []struct {
			Code string `xml:"formatCode,attr"`
			ID   int    `xml:"numFmtId,attr"`
		} `xml:"numFmts>numFmt"`
		Styles []struct {
			ID int `xml:"numFmtId,attr"`
		} `xml:"cellXfs>xf"`
	}
	read("xl/workbook.xml", &book)
	read("xl/_rels/workbook.xml.rels", &rels)
	read("xl/styles.xml", &styles)
	targets := map[string]string{}
	for _, rel := range rels.Items {
		targets[rel.ID] = "xl/" + rel.Target
	}
	if len(book.Sheets) != len(sheets) || len(targets) != len(sheets)+1 {
		t.Fatalf("unexpected sheets or relationships: %v, %v", book, rels)
	}
	for i, item := range book.Sheets {
		var sheet worksheet
		read(targets[item.ID], &sheet)
		if item.Name != sheets[i].Name || len(sheet.Rows) != result.Sheets[i].RowCount+1 ||
			sheet.Filter.Ref != []string{"A1:G3", "A1:A1", "A1:C2"}[i] || sheet.Pane.State != "frozen" {
			t.Fatalf("unexpected sheet %d: %q, %d rows, %s", i+1, item.Name, len(sheet.Rows), sheet.Filter.Ref)
		}
		for j, row := range sheet.Rows {
			for _, c := range row.Cells {
				if c.Formula != nil || j == 0 && (c.Type != "inlineStr" || c.Style != 1) {
					t.Fatalf("unexpected cell %s: %+v", c.Ref, c)
				}
			}
		}
		if i == 0 {
			check := func(cell sheetCell, typ, value string) {
				t.Helper()
				got := cell.Text
				if typ != "inlineStr" {
					got = cell.Value
				}
				if cell.Type != typ || got == nil || *got != value {
					t.Fatalf("%s expected %s %q, got %+v", cell.Ref, typ, value, cell)
				}
			}
			row, second := sheet.Rows[1].Cells, sheet.Rows[2].Cells
			check(row[0], "inlineStr", "0007")
			check(row[1], "n", "-1.25")
			check(row[2], "n", "45351")
			style := styles.Styles[row[2].Style]
			if len(styles.Formats) != 1 || styles.Formats[0].Code != "yyyy-mm-dd" || styles.Formats[0].ID != style.ID {
				t.Fatalf("missing date format: %+v", styles)
			}
			check(row[3], "b", "1")
			check(row[4], "inlineStr", "12345678901234567890")
			check(row[5], "inlineStr", "=1+2")
			check(row[6], "inlineStr", "")
			check(second[0], "inlineStr", "  008  ")
			check(second[3], "b", "0")
			check(second[4], "inlineStr", "12.3400")
			check(second[5], "inlineStr", "@SUM(A1)")
			for _, c := range []sheetCell{second[1], second[2], second[6]} {
				if c.Style != 3 || c.Text != nil || c.Value != nil {
					t.Fatalf("expected blank NULL at %s", c.Ref)
				}
			}
		}
		if i == 2 {
			for j, want := range []string{"false", "1900-01-01", "+12.3400"} {
				c := sheet.Rows[1].Cells[j]
				if c.Type != "inlineStr" || c.Text == nil || *c.Text != want {
					t.Fatalf("sheet inherited types from a previous input: %+v", c)
				}
			}
		}
	}
}

func TestWorkbookDateSystem(t *testing.T) {
	sheet := testSheet("Dates", []string{"day"}, []string{"1900-01-01"}, []string{"1900-02-28"}, []string{"1900-03-01"}, []string{"9999-12-31"})
	sheet.Types = map[string]string{"day": "date"}
	path := filepath.Join(t.TempDir(), "dates.xlsx")
	if _, err := Workbook(t.Context(), path, []Sheet{sheet}); err != nil {
		t.Fatal(err)
	}
	z, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	raw, err := fs.ReadFile(z, "xl/worksheets/sheet1.xml")
	if err != nil {
		t.Fatal(err)
	}
	var got worksheet
	if err := xml.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{"1", "59", "61", "2958465"} {
		c := got.Rows[i+1].Cells[0]
		if c.Type != "n" || c.Value == nil || *c.Value != want {
			t.Errorf("expected date serial %s at %s", want, c.Ref)
		}
	}
}

func TestWorkbookNamesAndLimits(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.xlsx")
	valid := testSheet("SÃO", []string{"v"})
	for _, name := range []string{"", "  ", "são", "hISTory", "'a", "a'", "a\nb", "\xff", "\ufffe", strings.Repeat("𝄞", 16),
		"[", "]", "a/b", "a\\b", "?", "*", ":"} {
		if _, err := Workbook(t.Context(), path, []Sheet{valid, {Name: name}}); err == nil || !strings.Contains(err.Error(), "sheet 2") {
			t.Fatalf("invalid name %q: %v", name, err)
		}
	}
	for _, sheets := range [][]Sheet{nil, make([]Sheet, MaxSheets+1)} {
		if _, err := Workbook(t.Context(), path, sheets); err == nil || !strings.Contains(err.Error(), "1 to 255") {
			t.Fatal("unexpected sheet count error", err)
		}
	}
	valid.Name = strings.Repeat("𝄞", 15) + "s"
	if _, err := Workbook(t.Context(), path, []Sheet{valid}); err != nil {
		t.Fatal("rejected valid name", err)
	}
}

func TestWorkbookDiscardsPartialFiles(t *testing.T) {
	path := filepath.Join(t.TempDir(), "new.xlsx")
	first := testSheet("First", []string{"id"}, []string{"0007"})
	for _, tc := range []struct{ typ, value, want string }{
		{"number", "=private", "A2"}, {"number", "1234567890123456", "15 significant"},
		{"date", "1900-02-29", "YYYY-MM-DD"}, {"date", "1899-12-31", "A2"},
		{"boolean", "private", "true, false"}, {"text", strings.Repeat("a", 32768), "32767"},
		{"unknown", "", "expected type"},
	} {
		second := testSheet("Second", []string{"v"}, []string{tc.value})
		second.Types = map[string]string{"v": tc.typ}
		got, err := Workbook(t.Context(), path, []Sheet{first, second})
		if err == nil || !strings.Contains(err.Error(), "sheet 2") || !strings.Contains(err.Error(), tc.want) ||
			strings.Contains(err.Error(), "private") || got.RowCount != 0 || len(got.Sheets) != 0 || len(got.Files) != 0 {
			t.Fatalf("type %s: %+v, %v", tc.typ, got, err)
		}
	}
	for _, columns := range [][]string{{"v", "v"}, {"V"}} {
		empty := testSheet("Empty", columns)
		empty.Types = map[string]string{"v": "number"}
		if _, err := Workbook(t.Context(), path, []Sheet{first, empty}); err == nil || !strings.Contains(err.Error(), "type selector") {
			t.Fatal("ambiguous or missing type on empty sheet", err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	last := Sheet{Name: "Last", Read: func(context.Context) (*db.QueryResult, error) {
		cancel()
		return &db.QueryResult{Columns: []string{"id"}}, nil
	}}
	if _, err := Workbook(ctx, path, []Sheet{first, last}); !errors.Is(err, context.Canceled) {
		t.Fatal("expected cancellation", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("partial output survived", err)
	}
}

func TestExcelNumber(t *testing.T) {
	for _, value := range []string{"-2.75", "0", "0.000", "123456789012345", "+000.00012345678901234500", "1E+21", "-2.2251e-308", "9.99999999999999e307"} {
		if !excelNumber(value) {
			t.Errorf("rejected %q", value)
		}
	}
	for _, value := range []string{"", "NaN", "Inf", "-Inf", "0x1p2", "1_000", "1,000", "1e-400", "1e-308", "1e308", "1e400", "1.000000000000001", "1</v>", "+2-1", " 2"} {
		if excelNumber(value) {
			t.Errorf("accepted %q", value)
		}
	}
}
