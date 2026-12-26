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
	return lipgloss.NewStyle().Foreground(fg).Bold(bold).Render(s)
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

func (g Grid) line(row, first int, widths []int, selected int, colors bool) string {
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
		case c == selected && colors:
			s = lipgloss.NewStyle().Background(t.Selected).Foreground(t.Fg).Bold(true).Render(s)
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

func (g Grid) draw(first int, widths []int, start, end, row, col int, colors bool) string {
	lines := []string{g.line(-1, first, widths, -1, colors)}
	bars := make([]string, len(widths))
	for i, w := range widths {
		bars[i] = strings.Repeat("─", w)
	}
	lines = append(lines, paint(strings.Join(bars, "─┼─"), theme.Active.Border, false, colors))
	for i := start; i < end; i++ {
		selected := -1
		if i == row {
			selected = col
		}
		lines = append(lines, g.line(i, first, widths, selected, colors))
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
		return g.draw(0, g.widths, 0, len(g.Data.Rows), -1, -1, colors)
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
	if len(g.widths) == 0 || width < 1 || height < 1 {
		return ""
	}
	widths := make([]int, 0, len(g.widths))
	first, used := 0, 0
	for i, w := range g.widths {
		w = min(w, width, max(16, width/2))
		if len(g.widths) == 1 {
			w = min(g.widths[i], width)
		}
		for used+w > width && len(widths) > 0 && i <= col {
			used -= widths[0] + 3
			widths = widths[1:]
			first++
		}
		if used+w > width {
			break
		}
		widths = append(widths, w)
		used += w + 3
	}
	n := max(0, height-2)
	start := max(0, min(row-n/2, len(g.Data.Rows)-n))
	return g.draw(first, widths, start, min(start+n, len(g.Data.Rows)), row, col, true)
}
