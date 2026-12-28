// Package render contains the terminal presentation shared by the CLI and TUI.
package render

import (
	"fmt"
	"image/color"
	"slices"
	"strings"
	"unicode"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/theme"
)

// Cell keeps database text on a single line and prevents terminal control codes
// from escaping the cell. JSON, CSV and clipboard use the original value.
func Cell(s string) string {
	return strings.Map(func(r rune) rune {
		switch r {
		case '\n':
			return '↵'
		case '\t':
			return '⇥'
		case '\r':
			return '␍'
		case '\x1b':
			return '␛'
		}
		if unicode.IsControl(r) {
			return '�'
		}
		return r
	}, s)
}

func pad(s string, width int, right bool) string {
	return align(ansi.Truncate(s, width, "…"), width, right)
}

func align(s string, width int, right bool) string {
	spaces := strings.Repeat(" ", max(0, width-ansi.StringWidth(s)))
	if right {
		return spaces + s
	}
	return s + spaces
}

func paint(s string, fg color.Color, bold, colors bool) string {
	if !colors {
		return s
	}
	return lipgloss.NewStyle().Foreground(fg).Bold(bold && theme.Bold).Render(s)
}

// CellHighlight uses source coordinates, independent of selection and projection.
type CellHighlight struct{ Row, Column int }

// Grid measures cells once. A repaint only formats the visible rows.
type Grid struct {
	Data          *db.QueryResult
	Sparkline     *Sparkline
	Partial       bool
	Highlight     func(row, col int) bool // optional emphasis in the interactive grid
	EditHighlight *CellHighlight
	widths        []int
	projection    *Projection
	heldWidths    []int
	heldRows      int
	pinned        int
	sorted        int
	desc          bool
}

// AppendBatch merges measurements made by the query worker. While browsing,
// keep the viewport anchored even at the old last row or when a field widens.
func (g *Grid) AppendBatch(batch Grid, browsing bool) {
	if browsing && g.heldWidths == nil {
		g.heldWidths, g.heldRows = slices.Clone(g.widths), len(g.Data.Rows)
	}
	g.Data.AppendBatch(batch.Data)
	for i, w := range batch.widths {
		g.widths[i] = max(g.widths[i], w)
	}
}

// ReleaseViewport lets the next navigation use all rows and measured widths.
func (g *Grid) ReleaseViewport() { g.heldWidths = nil }

func NewGrid(data *db.QueryResult) Grid {
	g := Grid{Data: data, pinned: -1, sorted: -1}
	if data == nil {
		return g
	}
	g.widths = make([]int, len(data.Columns))
	for c, name := range data.Columns {
		g.widths[c] = max(1, ansi.StringWidth(Cell(name)))
		for r := range data.Rows {
			g.widths[c] = max(g.widths[c], ansi.StringWidth(g.value(r, c)))
		}
	}
	return g
}

func (g Grid) value(r, c int) string {
	if g.Data.IsNull(r, c) {
		return "NULL"
	}
	s := g.Data.Rows[r][c]
	switch s {
	case "":
		return "''"
	case "NULL":
		return "'NULL'"
	default:
		return Cell(s)
	}
}

func (g Grid) line(row, first int, widths []int, colors bool) string {
	t := theme.Active
	parts := make([]string, len(widths))
	for i, w := range widths {
		c := first + i
		numeric := c < len(g.Data.Numeric) && g.Data.Numeric[c]
		value := Cell(g.Data.Columns[c])
		if row >= 0 {
			value = g.value(row, c)
		}
		s := pad(value, w, numeric)
		switch {
		case row < 0:
			s = paint(s, t.Secondary, true, colors)
		case g.Data.IsNull(row, c):
			s = paint(s, t.Muted, false, colors)
		case numeric:
			s = paint(s, t.Warning, false, colors)
		}
		parts[i] = s
	}
	return strings.Join(parts, paint(" │ ", t.Border, false, colors))
}

func (g Grid) draw(first int, widths []int, start, end int, colors bool) string {
	lines := []string{g.line(-1, first, widths, colors)}
	bars := make([]string, len(widths))
	for i, w := range widths {
		bars[i] = strings.Repeat("─", w)
	}
	lines = append(lines, paint(strings.Join(bars, "─┼─"), theme.Active.Border, false, colors))
	for i := start; i < end; i++ {
		lines = append(lines, g.line(i, first, widths, colors))
	}
	return strings.Join(lines, "\n")
}

// Table expands wide results into records so a CLI never silently drops data.
func (g Grid) Table(width int, colors bool) string {
	if len(g.widths) == 0 {
		return ""
	}
	total := (len(g.widths) - 1) * 3
	for _, w := range g.widths {
		total += w
	}
	if total <= width || len(g.Data.Rows) == 0 {
		return g.draw(0, g.widths, 0, len(g.Data.Rows), colors)
	}
	records := make([]string, len(g.Data.Rows))
	for i := range records {
		records[i] = g.Record(i, width, colors)
	}
	return strings.Join(records, "\n")
}

// Record displays all columns and wraps the full value for inspection.
func (g Grid) Record(row, width int, colors bool) string {
	labelWidth := 0
	for _, name := range g.Data.Columns {
		labelWidth = max(labelWidth, ansi.StringWidth(Cell(name)))
	}
	labelWidth = min(labelWidth, max(1, width/3))
	lines := []string{paint(fmt.Sprintf("─ Row %d ", row+1), theme.Active.Primary, true, colors)}
	for c, name := range g.Data.Columns {
		label := Cell(name)
		if ansi.StringWidth(label) > labelWidth {
			lines = append(lines, paint(ansi.Hardwrap(label, width, true), theme.Active.Secondary, true, colors))
			label = ""
		}
		key := paint(pad(label, labelWidth, false), theme.Active.Secondary, true, colors)
		value := ansi.Hardwrap(g.value(row, c), max(1, width-labelWidth-3), true)
		lines = append(lines, key+" │ "+strings.ReplaceAll(value, "\n", "\n"+strings.Repeat(" ", labelWidth)+" │ "))
	}
	return strings.Join(lines, "\n")
}

// Window keeps the header and selected cell on screen in both directions.
func (g Grid) Window(width, height, row, col int) string {
	return g.window(width, height, row, col, true)
}

// PassiveWindow retains the viewport when focus moves to a different panel.
func (g Grid) PassiveWindow(width, height, row, col int) string {
	return g.window(width, height, row, col, false)
}

const (
	gridHeadingRows = 1
	gridGap         = 3 // whitespace between fields
)

// Both the renderer and mouse selection use these terminal-cell coordinates.
type gridViewport struct {
	start, end, gutter int
	columns, widths    []int
	leftHidden         bool
}

// Pin keeps the source order intact for copying, record details and foreign keys.
func (g *Grid) Pin(col int) {
	if col < 0 || col >= len(g.widths) {
		col = -1
	}
	g.pinned = col
}

// SetSort marks an order already applied by the database.
func (g *Grid) SetSort(col int, desc bool) {
	g.sorted, g.desc = col, desc
}

func (g Grid) columnWidth(col int) int {
	w := g.widths[col]
	if col == g.sorted {
		w += 2
	}
	return w
}

func (g Grid) visiblePin(width int) int {
	if width < 18 || g.ColumnCount() < 2 || g.ColumnPosition(g.pinned) < 0 {
		return -1
	}
	return g.pinned
}

// StepColumn follows the displayed order when the pinned field moves to the left.
func (g Grid) StepColumn(width, col, delta int) int {
	pin := g.ColumnPosition(g.visiblePin(width))
	pos := g.ColumnPosition(col)
	if pin >= 0 {
		if pos == pin {
			pos = 0
		} else if pos < pin {
			pos++
		}
	}
	pos = max(0, min(pos+delta, g.ColumnCount()-1))
	if pin >= 0 {
		if pos == 0 {
			pos = pin
		} else if pos <= pin {
			pos--
		}
	}
	return g.SourceColumn(pos)
}

func (g Grid) viewport(width, height, row, col int) gridViewport {
	if len(g.widths) == 0 || width < 1 || height < 1 {
		return gridViewport{}
	}
	rows := len(g.Data.Rows)
	if g.heldWidths != nil {
		g.widths, rows = g.heldWidths, g.heldRows
	}
	v := g.columnViewport(width, col)
	n := g.PageRows(height)
	v.start = max(0, min(row-n/2, rows-n))
	v.end = min(v.start+n, len(g.Data.Rows))
	return v
}

// Column placement is independent of the rows, including while a page loads.
func (g Grid) columnViewport(width, col int) gridViewport {
	var v gridViewport
	pin := g.visiblePin(width)
	if width >= 18 {
		v.gutter = 2
		width -= 2
	}
	if pin >= 0 {
		w := g.fixedWidth(pin)
		if w == 0 {
			w = g.columnWidth(pin) + 2
		}
		w = min(w, width/3)
		v.columns = append(v.columns, pin)
		v.widths = append(v.widths, w)
		width -= w + gridGap
	}
	var columns, widths []int
	used := 0
	selected := g.ColumnPosition(col)
	for pos := range g.ColumnCount() {
		i := g.SourceColumn(pos)
		if i == pin {
			continue
		}
		w := g.fixedWidth(i)
		if w == 0 {
			w = g.columnWidth(i)
			if g.ColumnCount() > 1 {
				w = min(w, max(16, width/2))
			}
		}
		w = min(w, width)
		for used+w > width && len(widths) > 0 && pos <= selected && col != pin {
			used -= widths[0] + gridGap
			columns, widths = columns[1:], widths[1:]
			v.leftHidden = true
		}
		if used+w > width {
			break
		}
		columns = append(columns, i)
		widths = append(widths, w)
		used += w + gridGap
	}
	if len(widths) > 1 {
		extra := min(12, (width-used+gridGap)/len(widths))
		for i := range widths {
			if g.fixedWidth(columns[i]) == 0 {
				widths[i] += extra
			}
		}
	}
	if pin < 0 {
		v.columns, v.widths = columns, widths
	} else {
		v.columns = append(v.columns, columns...)
		v.widths = append(v.widths, widths...)
	}
	return v
}

// Column padding belongs to the cell. The gutter and gaps are separate.
func (v gridViewport) columnAt(x int) (int, bool) {
	x -= v.gutter
	for i, w := range v.widths {
		if x < 0 {
			break
		}
		if x < w {
			return v.columns[i], true
		}
		x -= w + gridGap
	}
	return 0, false
}

func (g Grid) HeaderAt(x, width, col int) (int, bool) {
	return g.viewport(width, 1, 0, col).columnAt(x)
}

func (g Grid) CellAt(x, y, width, height, row, col int) (int, int, bool) {
	if x < 0 || x >= width || y < gridHeadingRows || y >= height {
		return 0, 0, false
	}
	v := g.viewport(width, height, row, col)
	target := v.start + y - gridHeadingRows
	if target >= v.end {
		return 0, 0, false
	}
	c, ok := v.columnAt(x)
	return target, c, ok
}

// Field returns the terminal-safe version of a value, shared by the inspector.
// The underlying row remains untouched for copying and relationship lookups.
func (g Grid) Field(row, col int) string { return g.value(row, col) }

// The interactive grid is deliberately denser than the CLI's ruled table.
// Keep the same cell coordinates when focus changes.
func (g Grid) window(width, height, row, col int, active bool) string {
	v := g.viewport(width, height, row, col)
	if len(v.widths) == 0 {
		return ""
	}
	t := theme.Active
	line := func(r int) string {
		selected := active && row == r && r >= 0
		prefix := strings.Repeat(" ", v.gutter)
		if v.gutter > 0 {
			if selected {
				prefix = paint(theme.Symbol("› ", "> "), t.Primary, theme.Bold, true)
			}
			if r < 0 && v.leftHidden {
				prefix = paint(theme.Symbol("‹ ", "< "), t.Muted, false, true)
			}
		}
		var line strings.Builder
		for i, w := range v.widths {
			gap := prefix
			if i > 0 {
				gap = strings.Repeat(" ", gridGap)
			}
			c := v.columns[i]
			number := c < len(g.Data.Numeric) && g.Data.Numeric[c]
			value := Cell(g.Data.Columns[c])
			style := lipgloss.NewStyle()
			if r < 0 {
				style = style.Foreground(t.Muted)
				if c == g.sorted {
					arrow := theme.Symbol("↑ ", "^ ")
					if g.desc {
						arrow = theme.Symbol("↓ ", "v ")
					}
					value = arrow + value
					style = style.Foreground(t.Primary).Bold(theme.Bold)
				}
				if active && len(g.Data.Rows) == 0 && c == col {
					style = style.Foreground(t.Primary).Reverse(true)
				}
				if c == g.visiblePin(width) {
					value = theme.Symbol("◆ ", "* ") + value
					style = style.Foreground(t.Primary)
				}
			} else {
				value = g.value(r, c)
				switch {
				case selected && c == col:
					style = style.Foreground(t.Primary).Reverse(true).Bold(theme.Bold)
				case g.Highlight != nil && g.Highlight(r, c):
					style = style.Foreground(t.Success).Bold(theme.Bold)
				case g.Data.IsNull(r, c):
					style = style.Foreground(t.Muted).Italic(theme.Italic)
				case number && !selected:
					style = style.Foreground(t.Warning)
				}
				if mark := g.EditHighlight; mark != nil && mark.Row == r && mark.Column == c {
					style = style.Foreground(t.Success).Underline(true)
				}
			}
			value = ansi.Truncate(value, w, theme.Symbol("…", strings.Repeat(".", min(w, 3))))
			if r < 0 && active && c == col && v.gutter > 0 {
				// Borrow two cells from the gap before the selected heading.
				// Right-aligned labels keep the marker beside the name.
				mark := theme.Symbol("› ", "> ")
				if i == 0 && v.leftHidden {
					mark = theme.Symbol("‹›", "<>")
				}
				gap = strings.Repeat(" ", max(0, ansi.StringWidth(gap)-2))
				value, w = mark+value, w+2
				style = style.Foreground(t.Primary)
			}
			line.WriteString(gap)
			line.WriteString(style.Render(align(value, w, number)))
		}
		out := line.String()
		if selected {
			out = theme.Fill(out+strings.Repeat(" ", max(0, width-ansi.StringWidth(out))), t.Selected)
		}
		return out
	}
	lines := []string{line(-1)}
	for r := v.start; r < v.end; r++ {
		lines = append(lines, line(r))
	}
	if g.sparklineFits(height) {
		lines = append(lines, g.sparklineLines(v, width, row)...)
	}
	return strings.Join(lines, "\n")
}
