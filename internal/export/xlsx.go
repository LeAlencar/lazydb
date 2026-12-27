package export

import (
	"archive/zip"
	"bufio"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

const (
	maxSheetRows = 1_048_576 // includes the header
	maxSheetCols = 16_384
)

// Stream worksheets in order. Inline strings keep text literal without a
// shared string table. Only workbook's explicit selections enable typed cells.
type workbook struct {
	archive *zip.Writer
	sheet   *bufio.Writer
	letters []string
	row     int
	kinds   []cellKind
	dates   bool
}

func newWorkbook(out io.Writer, columns []string) (*workbook, error) {
	b := &workbook{archive: zip.NewWriter(out)}
	if err := b.startSheet(1, columns, nil); err != nil {
		return nil, err
	}
	return b, nil
}

func (b *workbook) startSheet(id int, columns []string, kinds []cellKind) error {
	if len(columns) == 0 || len(columns) > maxSheetCols {
		return fmt.Errorf("XLSX requires 1 to %d columns", maxSheetCols)
	}
	part, err := b.archive.Create(fmt.Sprintf("xl/worksheets/sheet%d.xml", id))
	if err != nil {
		return err
	}
	b.sheet, b.row = bufio.NewWriter(part), 0
	b.letters, b.kinds = make([]string, len(columns)), kinds
	for i := range columns {
		// One-based base 26, from A through XFD.
		for n := i + 1; n > 0; n = (n - 1) / 26 {
			b.letters[i] = string(rune('A'+(n-1)%26)) + b.letters[i]
		}
	}
	b.sheet.WriteString(`<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">
<sheetViews><sheetView workbookViewId="0">
<pane ySplit="1" topLeftCell="A2" activePane="bottomLeft" state="frozen"/>
<selection pane="bottomLeft" activeCell="A2" sqref="A2"/>
</sheetView></sheetViews>
<sheetFormatPr defaultColWidth="24" defaultRowHeight="15"/>
<sheetData>`)
	return b.writeRows([][]string{columns}, nil)
}

func (b *workbook) writeRows(rows [][]string, isNull func(int, int) bool) error {
	if len(rows) > maxSheetRows-b.row {
		return fmt.Errorf("XLSX exceeds %d data rows plus the header", maxSheetRows-1)
	}
	w := b.sheet
	for i, row := range rows {
		if len(row) != len(b.letters) {
			return errors.New("XLSX row does not match the header")
		}
		b.row++
		number := strconv.Itoa(b.row)
		w.WriteString(`<row r="` + number + `">`)
		for j, value := range row {
			ref := b.letters[j] + number
			w.WriteString(`<c r="` + ref + `"`)
			if isNull != nil && isNull(i, j) {
				w.WriteString(` s="3"/>`)
				continue
			}
			if b.row > 1 && b.kinds != nil {
				switch kind := b.kinds[j]; kind {
				case cellText:
				case cellMasked:
					value = redacted
				default:
					if err := b.writeTyped(kind, value); err != nil {
						return fmt.Errorf("XLSX cell %s: %w", ref, err)
					}
					continue
				}
			}
			if b.row == 1 {
				w.WriteString(` s="1"`)
			} else {
				w.WriteString(` s="2"`)
			}
			w.WriteString(` t="inlineStr"><is><t xml:space="preserve">`)
			if err := writeXString(w, value, false); err != nil {
				return fmt.Errorf("XLSX cell %s: %w", ref, err)
			}
			w.WriteString(`</t></is></c>`)
		}
		w.WriteString(`</row>`)
	}
	return w.Flush()
}

// A control character will itself introduce an underscore, so guard the
// prefix in "_x0041\r" just as in a literal "_x0041_".
var xstringEscape = regexp.MustCompile(`^_x[0-9A-Fa-f]{4}[_\x00-\x08\x0B-\x1F\x{FFFE}\x{FFFF}]`)

// SpreadsheetML decodes _xHHHH_ even inside text nodes. Quote a literal
// escape's leading underscore, and encode CR and XML-forbidden characters
// before an XML reader can normalize or replace them. Input is valid UTF-8.
func writeXString(w io.StringWriter, s string, attribute bool) error {
	start, units, lines := 0, 0, 0
	for i, r := range s {
		units += utf16.RuneLen(r)
		if units > 32767 {
			return errors.New("exceeds 32767 UTF-16 code units")
		}
		var escape string
		switch {
		case r == '\n':
			lines++
			if lines > 253 {
				return errors.New("exceeds 253 line feeds")
			}
			continue
		case attribute && r == '"':
			escape = "&quot;"
		case r == '&':
			escape = "&amp;"
		case r == '<':
			escape = "&lt;"
		case r == '>':
			escape = "&gt;"
		case r == '_' && xstringEscape.MatchString(s[i:]):
			escape = "_x005F_"
		case r < 0x20 && r != '\t' || r == 0xfffe || r == 0xffff:
			escape = fmt.Sprintf("_x%04X_", r)
		default:
			continue
		}
		w.WriteString(s[start:i])
		w.WriteString(escape)
		start = i + utf8.RuneLen(r)
	}
	_, err := w.WriteString(s[start:])
	return err
}

// The filter range and truncation status are only known after the last batch.
// Write the workbook part last so neither requires seeking or a second pass.
func (b *workbook) endSheet() error {
	fmt.Fprintf(b.sheet, `</sheetData><autoFilter ref="A1:%s%d"/></worksheet>`, b.letters[len(b.letters)-1], b.row)
	return b.sheet.Flush()
}

func (b *workbook) finish(truncated bool) error {
	if err := b.endSheet(); err != nil {
		return err
	}
	name := "Results"
	if truncated {
		name = "Results (truncated)"
	}
	return b.closeArchive([]string{name})
}

func (b *workbook) closeArchive(names []string) error {
	var types, rels, sheets strings.Builder
	for i, name := range names {
		id := i + 1
		fmt.Fprintf(&types, `<Override PartName="/xl/worksheets/sheet%d.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/>`, id)
		fmt.Fprintf(&rels, `<Relationship Id="rId%d" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet%d.xml"/>`, id, id)
		sheets.WriteString(`<sheet name="`)
		if err := writeXString(&sheets, name, true); err != nil {
			return err
		}
		fmt.Fprintf(&sheets, `" sheetId="%d" r:id="rId%d"/>`, id, id)
	}
	formats, count, dateStyle := "", 4, ""
	if b.dates {
		formats = `<numFmts count="1"><numFmt numFmtId="164" formatCode="yyyy-mm-dd"/></numFmts>`
		count++
		dateStyle = `<xf numFmtId="164" fontId="0" fillId="0" borderId="0" xfId="0" applyNumberFormat="1"/>`
	}
	for _, part := range []struct{ path, xml string }{
		{"[Content_Types].xml", fmt.Sprintf(contentTypesXML, types.String())},
		{"_rels/.rels", packageRelsXML},
		{"xl/_rels/workbook.xml.rels", fmt.Sprintf(workbookRelsXML, rels.String(), len(names)+1)},
		{"xl/styles.xml", fmt.Sprintf(stylesXML, formats, count, dateStyle)},
		{"xl/workbook.xml", fmt.Sprintf(workbookXML, sheets.String())},
	} {
		w, err := b.archive.Create(part.path)
		if err != nil {
			return err
		}
		if _, err := io.WriteString(w, part.xml); err != nil {
			return err
		}
	}
	return b.archive.Close()
}

const contentTypesXML = `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">
<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>
<Default Extension="xml" ContentType="application/xml"/>
<Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/>
<Override PartName="/xl/styles.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.styles+xml"/>
%s
</Types>`

const packageRelsXML = `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="xl/workbook.xml"/>
</Relationships>`

const workbookRelsXML = `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
%s
<Relationship Id="rId%d" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles" Target="styles.xml"/>
</Relationships>`

const workbookXML = `<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"
 xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships">
<bookViews><workbookView/></bookViews>
<sheets>%s</sheets>
</workbook>`

// Cell styles in order: default, header, literal text, shaded blank (NULL), optional date.
const stylesXML = `<styleSheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">
%s<fonts count="2">
<font><sz val="11"/><name val="Calibri"/></font>
<font><b/><color rgb="FFFFFFFF"/><sz val="11"/><name val="Calibri"/></font>
</fonts>
<fills count="4">
<fill><patternFill patternType="none"/></fill>
<fill><patternFill patternType="gray125"/></fill>
<fill><patternFill patternType="solid"><fgColor rgb="FF15565D"/></patternFill></fill>
<fill><patternFill patternType="solid"><fgColor rgb="FFE2E8F0"/></patternFill></fill>
</fills>
<borders count="1"><border/></borders>
<cellStyleXfs count="1"><xf numFmtId="0" fontId="0" fillId="0" borderId="0"/></cellStyleXfs>
<cellXfs count="%d">
<xf numFmtId="0" fontId="0" fillId="0" borderId="0" xfId="0"/>
<xf numFmtId="49" fontId="1" fillId="2" borderId="0" xfId="0" applyNumberFormat="1" applyFont="1" applyFill="1" applyAlignment="1"><alignment wrapText="1" vertical="center"/></xf>
<xf numFmtId="49" fontId="0" fillId="0" borderId="0" xfId="0" applyNumberFormat="1" applyAlignment="1"><alignment wrapText="1" vertical="top"/></xf>
<xf numFmtId="0" fontId="0" fillId="3" borderId="0" xfId="0" applyFill="1"/>
%s</cellXfs>
<cellStyles count="1"><cellStyle name="Normal" xfId="0" builtinId="0"/></cellStyles>
</styleSheet>`
