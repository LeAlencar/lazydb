package export

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/go-pdf/fpdf"
	"github.com/lealencar/lazydb/internal/db"
	"golang.org/x/image/font/gofont/gomono"
	"golang.org/x/image/font/sfnt"
)

const (
	// fpdf retains page commands until Output. Bound both the document and
	// the amount of text wrapped at once, including explicit line breaks.
	maxPDFPages   = 1000
	maxPDFColumns = 256
	maxPDFBytes   = 64 << 10
	pdfGroupSize  = 6

	// Landscape A4, in points.
	pdfMargin  = 32
	pdfGutter  = 52 // row numbers
	pdfPadding = 6
	pdfLine    = 13
	pdfRowPad  = 8
)

type pdfReport struct {
	doc           *fpdf.Fpdf
	font          *sfnt.Font
	title         []string
	columns       int
	width, bottom float64
	groups        []pdfGroup
}

// Each horizontal slice of a wide table keeps its own current page. A tall
// cell in one slice needn't leave pages of blank space in the others.
type pdfGroup struct {
	start, page   int
	width, top, y float64
	header        []pdfCell
}

type pdfCell struct {
	lines []string
	null  bool
}

func newPDF(title string, columns []string) (*pdfReport, error) {
	if len(columns) == 0 || len(columns) > maxPDFColumns {
		return nil, fmt.Errorf("PDF requires 1 to %d columns", maxPDFColumns)
	}
	font, err := sfnt.Parse(gomono.TTF)
	if err != nil {
		return nil, err
	}
	doc := fpdf.New("L", "pt", "A4", "")
	doc.AddUTF8FontFromBytes("GoMono", "", bytes.Clone(gomono.TTF))
	doc.SetFont("GoMono", "", 16)
	doc.SetCellMargin(pdfPadding)
	if err := doc.Error(); err != nil {
		return nil, err
	}
	w, h := doc.GetPageSize()
	p := &pdfReport{doc: doc, font: font, columns: len(columns), width: w - 2*pdfMargin, bottom: h - 50}
	if title == "" {
		title = "Query results"
	}
	title, err = p.text(title)
	if err != nil {
		return nil, fmt.Errorf("PDF title: %w", err)
	}
	p.title = p.wrap(title, p.width)
	if len(p.title) > 2 {
		return nil, errors.New("PDF title exceeds 2 lines")
	}
	doc.SetTitle(title, true)
	doc.SetFontSize(10)
	for start := 0; start < len(columns); start += pdfGroupSize {
		end := min(start+pdfGroupSize, len(columns))
		g := pdfGroup{start: start, width: (p.width - pdfGutter) / float64(end-start)}
		for j := start; j < end; j++ {
			name, err := p.text(columns[j])
			if err != nil {
				return nil, fmt.Errorf("PDF column %d: %w", j+1, err)
			}
			lines := p.wrap(name, g.width)
			if len(lines) > 6 {
				return nil, fmt.Errorf("PDF column %d header exceeds 6 lines", j+1)
			}
			g.header = append(g.header, pdfCell{lines: lines})
		}
		if err := p.newPage(&g); err != nil {
			return nil, err
		}
		p.groups = append(p.groups, g)
	}
	return p, nil
}

// Only pass printable, supported BMP glyphs to fpdf's UTF-16 text encoder.
// Make controls and missing glyphs visible instead of silently losing them.
// Text and SetTitle handle PDF string escaping, including parentheses and backslashes.
func (p *pdfReport) text(s string) (string, error) {
	if len(s) > maxPDFBytes {
		return "", fmt.Errorf("exceeds %d bytes", maxPDFBytes)
	}
	if !utf8.ValidString(s) {
		return "", errors.New("invalid UTF-8")
	}
	var text strings.Builder
	for _, r := range strings.ReplaceAll(s, "\r\n", "\n") {
		if r == '\n' || r >= ' ' && r <= '~' {
			text.WriteRune(r)
			continue
		}
		glyph, err := p.font.GlyphIndex(nil, r)
		if err != nil {
			return "", err
		}
		if r <= 0xffff && unicode.IsPrint(r) && glyph != 0 {
			text.WriteRune(r)
		} else {
			fmt.Fprintf(&text, "[%U]", r)
		}
	}
	return text.String(), nil
}

func (p *pdfReport) wrap(text string, width float64) []string {
	// SplitText discards trailing newlines. Preserve explicit blank lines.
	var lines []string
	for line := range strings.SplitSeq(text, "\n") {
		if line == "" {
			lines = append(lines, "")
		} else {
			lines = append(lines, p.doc.SplitText(line, width)...)
		}
	}
	return lines
}

func pdfLines(cells []pdfCell) int {
	n := 1
	for _, cell := range cells {
		n = max(n, len(cell.lines))
	}
	return n
}

func (p *pdfReport) newPage(g *pdfGroup) error {
	d := p.doc
	if d.PageCount() >= maxPDFPages {
		return fmt.Errorf("PDF exceeds %d pages", maxPDFPages)
	}
	// AddPage appends after the current page, which may be in another group.
	d.SetPage(d.PageCount())
	d.AddPage()
	g.page = d.PageNo()
	d.SetTextColor(21, 86, 93)
	d.Text(pdfMargin, 30, "lazydb report")
	if p.columns > pdfGroupSize {
		label := fmt.Sprintf("Columns %d-%d of %d", g.start+1, g.start+len(g.header), p.columns)
		d.Text(pdfMargin+p.width-d.GetStringWidth(label), 30, label)
	}
	d.SetFontSize(16)
	g.y = 54
	for _, line := range p.title {
		d.Text(pdfMargin, g.y, line)
		g.y += 20
	}
	d.SetFontSize(10)
	p.drawRow(g, g.header, 0, 0, pdfLines(g.header))
	g.top = g.y
	return d.Error()
}

func (p *pdfReport) drawRow(g *pdfGroup, cells []pdfCell, number, start, count int) {
	d := p.doc
	h := float64(count*pdfLine + pdfRowPad)
	label := strconv.Itoa(number)
	switch {
	case number == 0:
		label = "Row"
		d.SetFillColor(21, 86, 93)
		d.SetTextColor(255, 255, 255)
	case number%2 == 0:
		d.SetFillColor(238, 245, 246)
	default:
		d.SetFillColor(255, 255, 255)
	}
	d.Rect(pdfMargin, g.y, p.width, h, "F")
	if number != 0 {
		d.SetTextColor(67, 97, 103)
		if start > 0 {
			label += "+"
		}
	}
	y := g.y + pdfLine
	d.Text(pdfMargin+pdfPadding, y, label)
	for j, cell := range cells {
		if cell.null {
			d.SetTextColor(95, 104, 117)
		} else if number != 0 {
			d.SetTextColor(24, 43, 55)
		}
		x := pdfMargin + pdfGutter + float64(j)*g.width + pdfPadding
		for i := start; i < min(start+count, len(cell.lines)); i++ {
			d.Text(x, y+float64((i-start)*pdfLine), cell.lines[i])
		}
	}
	g.y += h
}

func (p *pdfReport) writeBatch(ctx context.Context, batch *db.QueryResult, offset int) error {
	if len(batch.Columns) != p.columns {
		return errors.New("PDF batch does not match the header")
	}
	for i, row := range batch.Rows {
		for k := range p.groups {
			g := &p.groups[k]
			cells := make([]pdfCell, len(g.header))
			for j := range cells {
				col := g.start + j
				if batch.IsNull(i, col) {
					cells[j] = pdfCell{lines: []string{"SQL NULL"}, null: true}
					continue
				}
				text, err := p.text(row[col])
				if err != nil {
					return fmt.Errorf("PDF row %d, column %d: %w", offset+i+1, col+1, err)
				}
				cells[j].lines = p.wrap(text, g.width)
			}
			if err := p.writeRow(ctx, g, cells, offset+i+1); err != nil {
				return err
			}
		}
	}
	return p.doc.Error()
}

func (p *pdfReport) writeRow(ctx context.Context, g *pdfGroup, cells []pdfCell, number int) error {
	p.doc.SetPage(g.page)
	lines := pdfLines(cells)
	for start := 0; start < lines; {
		if err := ctx.Err(); err != nil {
			return err
		}
		room := int(p.bottom-g.y-pdfRowPad) / pdfLine
		// Keep a row together if it fits on a fresh page. Only split
		// oversized rows, repeating their number and the table header.
		fresh := int(p.bottom-g.top-pdfRowPad) / pdfLine
		if room == 0 || room < lines-start && lines <= fresh {
			if err := p.newPage(g); err != nil {
				return err
			}
			room = fresh
		}
		count := min(room, lines-start)
		p.drawRow(g, cells, number, start, count)
		start += count
	}
	return nil
}

// Counts and truncation are known only at EOF. Stamp all pages directly so
// user text is never interpreted as a placeholder for the total page count.
func (p *pdfReport) finish(ctx context.Context, w *bufio.Writer, result Summary) error {
	d := p.doc
	total := d.PageCount()
	summary := fmt.Sprintf("%s  ·  %d %s", db.RowCountLabel(result.RowCount), p.columns, plural(p.columns, "column"))
	for i := 1; i <= total; i++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		d.SetPage(i)
		d.SetDrawColor(174, 198, 199)
		d.Line(pdfMargin, p.bottom+6, pdfMargin+p.width, p.bottom+6)
		d.SetTextColor(21, 86, 93)
		y := p.bottom + 24
		d.Text(pdfMargin, y, summary)
		page := fmt.Sprintf("Page %d of %d", i, total)
		d.Text(pdfMargin+p.width-d.GetStringWidth(page), y, page)
		if result.Truncated {
			d.SetTextColor(156, 58, 20)
			d.Text(pdfMargin+230, y, "Truncated. More rows were available.")
		}
	}
	if err := d.Output(w); err != nil {
		return err
	}
	return w.Flush()
}
