package grid

import (
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/theme"
	"github.com/lealencar/lazydb/internal/tui/components"
)

// The cursor always names a source column, including duplicates. Anchor a
// wrapped value by byte in its display text so a resize retains the passage.
// Negative offsets select the extra label lines above the value.
type recordState struct {
	open            bool
	cue             string
	visible, offset int
	finding         bool
	draft           string
	matches         []int
}

func (m *Model) recordKey(key string, w, h int) tea.Cmd {
	if m.record.finding {
		m.editFieldSearch(key, "")
		return nil
	}
	switch key {
	case "enter":
		m.row, m.col = m.GridCursor()
		m.record = recordState{}
	case "y":
		value, _ := m.Selected()
		return Copy(value)
	case "left", "h":
		if m.row > 0 {
			m.SetCursor(m.row-1, m.col)
		}
	case "right", "l":
		if m.row+1 < len(m.Data.Rows) {
			m.SetCursor(m.row+1, m.col)
		}
	case "/":
		m.record.finding = true
	case "n", "N":
		m.nextField(key == "N")
	case "up", "k", "down", "j", "pgup", "pgdown", "home", "g", "end", "G":
		line := m.recordLine(max(1, w))
		switch key {
		case "home", "g":
			line.field(0)
			line.index = -len(line.heading)
		case "end", "G":
			line.field(len(m.Data.Columns) - 1)
			line.index = len(line.values) - 1
		default:
			delta := 1
			if key == "pgup" || key == "pgdown" {
				delta = max(1, h-2)
			}
			if key == "up" || key == "k" || key == "pgup" {
				delta = -delta
			}
			line.move(delta)
		}
		m.SetCursor(m.row, line.col)
		if line.index < 0 {
			m.record.offset = line.index
		} else {
			for _, part := range line.values[:line.index] {
				m.record.offset += len(part)
			}
		}
	}
	return nil
}

// Wrap only the fields visited by the viewport or a motion. A long label
// occupies lines before its value, so a jump can always show the value first.
type recordLine struct {
	grid              *Model
	width, labelWidth int
	col, index        int
	label             string
	heading, values   []string
}

func (m *Model) recordLine(w int) recordLine {
	line := recordLine{grid: m, width: w, labelWidth: 1}
	for _, name := range m.Data.Columns {
		line.labelWidth = max(line.labelWidth, ansi.StringWidth(render.Cell(name)))
	}
	line.labelWidth = min(line.labelWidth, w/3, max(0, w-7))
	line.field(m.col)
	if offset := m.record.offset; offset < 0 {
		line.index = max(-len(line.heading), offset)
	} else {
		for line.index+1 < len(line.values) && offset >= len(line.values[line.index]) {
			offset -= len(line.values[line.index])
			line.index++
		}
	}
	return line
}

func (l *recordLine) field(col int) {
	m := l.grid
	l.col, l.index = col, 0
	l.label, l.heading = render.Cell(m.Data.Columns[col]), nil
	if ansi.StringWidth(l.label) > l.labelWidth {
		l.heading = strings.Split(ansi.Hardwrap(l.label, max(1, l.width-2), true), "\n")
		l.label = ""
	}
	w := l.width
	if l.labelWidth > 0 {
		w -= l.labelWidth + 5 // cursor, label and divider
	}
	l.values = strings.Split(ansi.Hardwrap(m.Field(m.row, col), w, true), "\n")
}

// move stops at the first or last wrapped line, never crossing a row boundary.
func (l *recordLine) move(delta int) bool {
	col, index := l.col, l.index
	l.index += delta
	for l.index < -len(l.heading) && l.col > 0 {
		remaining := l.index + len(l.heading)
		l.field(l.col - 1)
		l.index = len(l.values) + remaining
	}
	for l.index >= len(l.values) && l.col+1 < len(l.grid.Data.Columns) {
		remaining := l.index - len(l.values)
		l.field(l.col + 1)
		l.index = remaining - len(l.heading)
	}
	l.index = max(-len(l.heading), min(l.index, len(l.values)-1))
	return l.col != col || l.index != index
}

func (l recordLine) view(active bool) string {
	marker := "  "
	if active {
		marker = components.Title(theme.Symbol("› ", "> "))
	}
	var content string
	switch {
	case l.index < 0:
		content = marker + components.Title(l.heading[len(l.heading)+l.index])
	case l.labelWidth == 0:
		content = l.values[l.index]
	default:
		name := ""
		if l.index == 0 {
			name = l.label
		}
		pad := strings.Repeat(" ", l.labelWidth-ansi.StringWidth(name))
		content = marker + components.Muted(name+pad+" │ ") + l.values[l.index]
	}
	content = ansi.Truncate(content, l.width, "…")
	if active {
		return theme.Fill(content, theme.Active.Selected)
	}
	return content
}

func (m Model) recordView(w, h int) string {
	if w < 1 || h < 1 {
		return ""
	}
	lines := []string{m.recordHeading(w)}
	if h == 1 {
		return lines[0]
	}
	// Center the selected line and use spare space at either boundary to
	// show neighboring fields. Measurement and rendering use the same wraps.
	cursor := m.recordLine(w)
	prev, next := cursor, cursor
	var above []string
	for len(above) < (h-1)/2 && prev.move(-1) {
		above = append(above, prev.view(false))
	}
	below := []string{cursor.view(true)}
	for len(above)+len(below) < h-1 && next.move(1) {
		below = append(below, next.view(false))
	}
	for len(above)+len(below) < h-1 && prev.move(-1) {
		above = append(above, prev.view(false))
	}
	slices.Reverse(above)
	lines = append(lines, above...)
	lines = append(lines, below...)
	return strings.Join(lines, "\n")
}

// SetRecordCue uses spare heading cells only and never changes the wrapped lines.
func (m *Model) SetRecordCue(cue string) { m.record.cue = cue }

func (m Model) recordHeading(w int) string {
	if m.record.finding {
		prompt := "/ Field  "
		room := max(1, w-len(prompt)-1)
		term := m.record.draft
		if excess := ansi.StringWidth(term) - room; excess > 0 {
			term = ansi.TruncateLeft(term, excess+1, "…")
		}
		return components.Title(ansi.Truncate(prompt+term+"_", w, ""))
	}
	label := render.Cell(m.Data.Columns[m.col])
	if label == "" {
		label = "(unnamed)"
	}
	if m.ColumnPosition(m.col) < 0 {
		label += " (hidden)"
	}
	title := fmt.Sprintf("Row %d · #%d %s", m.RowOffset+m.row+1, m.col+1, label)
	if m.record.matches != nil {
		status := "No match"
		if n := len(m.record.matches); n > 0 {
			status = fmt.Sprintf("%d hits", n)
			if i, ok := slices.BinarySearch(m.record.matches, m.col); ok {
				status = fmt.Sprintf("%d/%d", i+1, n)
			}
		}
		title = components.Across(w, ansi.Truncate(title, max(1, w-len(status)-2), "…"), status)
	}
	if m.record.cue != "" {
		title = components.Across(w, title, m.record.cue)
	}
	return components.Title(ansi.Truncate(title, w, "…"))
}
