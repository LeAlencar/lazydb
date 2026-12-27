package export

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/lealencar/lazydb/internal/db"
)

// MaxSheets bounds the number of offline inputs in a single export.
const MaxSheets = 255

// Sheet loads one reviewed result on demand. The writer releases it before
// reading the next sheet, so the workbook need not fit in memory.
type Sheet struct {
	Name  string
	Types map[string]string
	Mask  Mask
	Read  func(context.Context) (*db.QueryResult, error)
}

type SheetSummary struct {
	Name      string `json:"name"`
	RowCount  int    `json:"row_count"`
	Truncated bool   `json:"truncated"`
}

type WorkbookSummary struct {
	Summary
	Sheets []SheetSummary `json:"sheets"`
}

// Workbook writes exactly the requested names and order. Surface incomplete
// upstream results in the receipt without changing the reviewed sheet names.
func Workbook(ctx context.Context, path string, sheets []Sheet) (result WorkbookSummary, err error) {
	if len(sheets) == 0 || len(sheets) > MaxSheets {
		return result, fmt.Errorf("workbook requires 1 to %d sheets", MaxSheets)
	}
	names := make([]string, len(sheets))
	for i, sheet := range sheets {
		if err := checkSheetName(sheet.Name); err != nil {
			return result, fmt.Errorf("sheet %d: %w", i+1, err)
		}
		for j, prev := range names[:i] {
			if strings.EqualFold(prev, sheet.Name) {
				return result, fmt.Errorf("sheet %d: duplicate name of sheet %d", i+1, j+1)
			}
		}
		names[i] = sheet.Name
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	f, err := createPrivate(nil, path)
	if err != nil {
		return result, err
	}
	defer func() {
		err = errors.Join(err, f.Close())
		if err == nil {
			err = ctx.Err()
		}
		if err != nil {
			err = errors.Join(err, f.discard())
			result = WorkbookSummary{}
		}
	}()

	book := workbook{archive: zip.NewWriter(f)}
	for i, sheet := range sheets {
		summary, err := book.writeSheet(ctx, i+1, sheet)
		if err != nil {
			return WorkbookSummary{}, fmt.Errorf("sheet %d: %w", i+1, err)
		}
		result.Sheets = append(result.Sheets, summary)
		result.RowCount += summary.RowCount
		result.Truncated = result.Truncated || summary.Truncated
	}
	result.Files = []string{path}
	return result, book.closeArchive(names)
}

func checkSheetName(name string) error {
	if !utf8.ValidString(name) || strings.TrimSpace(name) == "" || len(utf16.Encode([]rune(name))) > 31 {
		return errors.New("expected a nonblank sheet name of at most 31 UTF-16 code units")
	}
	if strings.EqualFold(name, "History") {
		return errors.New("History is a reserved sheet name")
	}
	if strings.HasPrefix(name, "'") || strings.HasSuffix(name, "'") {
		return errors.New("sheet name cannot start or end with an apostrophe")
	}
	if strings.ContainsAny(name, "/\\?*:[]\ufffe\uffff") || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return errors.New(`sheet name cannot contain / \ ? * : [ ] or control characters`)
	}
	return nil
}

func (b *workbook) writeSheet(ctx context.Context, id int, sheet Sheet) (SheetSummary, error) {
	if err := ctx.Err(); err != nil {
		return SheetSummary{}, err
	}
	if sheet.Read == nil {
		return SheetSummary{}, errors.New("missing sheet input")
	}
	data, err := sheet.Read(ctx)
	if err != nil {
		return SheetSummary{}, err
	}
	if err := validateBatch(data, true, 0); err != nil {
		return SheetSummary{}, err
	}
	kinds, err := sheet.columnTypes(data.Columns)
	if err != nil {
		return SheetSummary{}, err
	}
	if err := b.startSheet(id, data.Columns, kinds); err != nil {
		return SheetSummary{}, err
	}
	if err := b.writeRows(data.Rows, data.IsNull); err != nil {
		return SheetSummary{}, err
	}
	return SheetSummary{Name: sheet.Name, RowCount: len(data.Rows), Truncated: data.Truncated}, b.endSheet()
}
