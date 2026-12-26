// Package render contains the terminal presentation shared by the CLI and TUI.
package render

import (
	"fmt"
	"image/color"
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
	s = ansi.Truncate(s, width, "…")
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

// Grid measures cells once. A repaint only formats the visible rows.
type Grid struct {
	Data   *db.QueryResult
	widths []int
}

func NewGrid(data *db.QueryResult) Grid {
	g := Grid{Data: data}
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
	first, start, end int
	gutter            int
	widths            []int
}

func (g Grid) viewport(width, height, row, col int) gridViewport {
	if len(g.widths) == 0 || width < 1 || height < 1 {
		return gridViewport{}
	}
	// The gutter keeps selection visible on monochrome terminals.
	gutter := 0
	if width >= 18 {
		gutter = 2
		width -= gutter
	}
	widths := make([]int, 0, len(g.widths))
	first, used := 0, 0
	for i, w := range g.widths {
		w = min(w, width, max(16, width/2))
		if len(g.widths) == 1 {
			w = min(g.widths[i], width)
		}
		for used+w > width && len(widths) > 0 && i <= col {
			used -= widths[0] + gridGap
			widths = widths[1:]
			first++
		}
		if used+w > width {
			break
		}
		widths = append(widths, w)
		used += w + gridGap
	}
	// Give short columns some breathing room without splitting a compact
	// table across a very wide terminal or hiding another column.
	if len(widths) > 1 {
		extra := min(12, (width-used+gridGap)/len(widths))
		for i := range widths {
			widths[i] += extra
		}
	}
	n := max(0, height-gridHeadingRows)
	start := max(0, min(row-n/2, len(g.Data.Rows)-n))
	return gridViewport{first: first, start: start, end: min(start+n, len(g.Data.Rows)), gutter: gutter, widths: widths}
}

// CellAt resolves a click in the same viewport as Window and PassiveWindow.
// Column padding belongs to the cell, but dividers and the gutter do not.
func (g Grid) CellAt(x, y, width, height, row, col int) (int, int, bool) {
	if x < 0 || x >= width || y < gridHeadingRows || y >= height {
		return 0, 0, false
	}
	v := g.viewport(width, height, row, col)
	target := v.start + y - gridHeadingRows
	if target >= v.end || x < v.gutter {
		return 0, 0, false
	}
	x -= v.gutter
	for i, w := range v.widths {
		if x < w {
			return target, v.first + i, true
		}
		x -= w + gridGap
		if x < 0 {
			break
		}
	}
	return 0, 0, false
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
			if r < 0 && v.first > 0 {
				prefix = paint(theme.Symbol("‹ ", "< "), t.Muted, false, true)
			}
		}
		cells := make([]string, len(v.widths))
		for i, w := range v.widths {
			c := v.first + i
			number := c < len(g.Data.Numeric) && g.Data.Numeric[c]
			value := Cell(g.Data.Columns[c])
			style := lipgloss.NewStyle()
			if r < 0 {
				style = style.Foreground(t.Muted)
			} else {
				value = g.value(r, c)
				switch {
				case selected && c == col:
					style = style.Foreground(t.Primary).Reverse(true).Bold(theme.Bold)
				case g.Data.IsNull(r, c):
					style = style.Foreground(t.Muted).Italic(theme.Italic)
				case number && !selected:
					style = style.Foreground(t.Warning)
				}
			}
			cells[i] = style.Render(pad(value, w, number))
		}
		out := prefix + strings.Join(cells, strings.Repeat(" ", gridGap))
		if selected {
			out = theme.Fill(out+strings.Repeat(" ", max(0, width-ansi.StringWidth(out))), t.Selected)
		}
		return out
	}
	lines := []string{line(-1)}
	for r := v.start; r < v.end; r++ {
		lines = append(lines, line(r))
	}
	return strings.Join(lines, "\n")
}
