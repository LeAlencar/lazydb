// Package grid shares keyboard navigation between table and SQL results.
package grid

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/atotto/clipboard"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/render"
)

type CopiedMsg struct{ Value string }
type CopyErrMsg struct{ Err error }

type Model struct {
	render.Grid
	row, col int
	detail   bool
	offset   int
}

func New(data *db.QueryResult) Model {
	return Model{Grid: render.NewGrid(data)}
}

func (m Model) Detail() bool { return m.detail }

func (m Model) Cursor() (int, int) { return m.row, m.col }

func (m *Model) SetCursor(row, col int) {
	if m.Data == nil {
		return
	}
	m.ReleaseViewport()
	m.row = max(0, min(row, len(m.Data.Rows)-1))
	m.col = max(0, min(col, len(m.Data.Columns)-1))
}

// JumpColumn leaves record detail and reveals a hidden catalog search hit.
func (m *Model) JumpColumn(col int) {
	if m.Data == nil || col < 0 || col >= len(m.Data.Columns) {
		return
	}
	if m.ColumnPosition(col) < 0 {
		order := m.ColumnOrder()
		for i := range order {
			if order[i].Index == col {
				order[i].Hidden = false
				break
			}
		}
		m.Arrange(order)
	}
	m.detail, m.offset = false, 0
	m.SetCursor(m.row, col)
}

func (m Model) Selected() (string, bool) {
	if m.Data == nil || len(m.Data.Rows) == 0 || len(m.Data.Columns) == 0 {
		return "", false
	}
	if m.Data.IsNull(m.row, m.col) {
		return "NULL", true
	}
	return m.Data.Rows[m.row][m.col], true
}

func (m Model) Position() string {
	if m.Data == nil || len(m.Data.Rows) == 0 {
		return ""
	}
	if m.detail {
		return "↑↓ scroll  ·  enter grid"
	}
	pos := fmt.Sprintf("row %d/%d  ·  col %d/%d", m.row+1, len(m.Data.Rows), m.ColumnPosition(m.col)+1, m.ColumnCount())
	if hidden := len(m.Data.Columns) - m.ColumnCount(); hidden > 0 {
		pos += fmt.Sprintf("  ·  %d hidden", hidden)
	}
	return pos
}

// Click selects a visible data cell using zero-based grid coordinates.
func (m *Model) Click(x, y, w, h int) bool {
	if m.detail {
		return false
	}
	row, col, ok := m.CellAt(x, y, w, h, m.row, m.col)
	if ok {
		m.SetCursor(row, col)
	}
	return ok
}

// Copy keeps clipboard IO off the event loop and reports to the owning tab.
func Copy(value string) tea.Cmd {
	return func() tea.Msg {
		if err := clipboard.WriteAll(value); err != nil {
			return CopyErrMsg{Err: err}
		}
		return CopiedMsg{Value: value}
	}
}

func (m *Model) Key(key string, w, h int) tea.Cmd {
	if m.Data == nil || len(m.Data.Columns) == 0 {
		return nil
	}
	switch key {
	case "left", "h":
		m.ReleaseViewport()
		m.col = m.StepColumn(w, m.col, -1)
		return nil
	case "right", "l":
		m.ReleaseViewport()
		m.col = m.StepColumn(w, m.col, 1)
		return nil
	}
	if len(m.Data.Rows) == 0 {
		return nil
	}
	if key == "enter" {
		m.detail = !m.detail
		m.offset = 0
		return nil
	}
	if key == "y" {
		value, _ := m.Selected()
		return Copy(value)
	}
	line, last, page := &m.row, len(m.Data.Rows)-1, m.PageRows(h)
	if m.detail {
		line = &m.offset
		last = max(0, strings.Count(m.Record(m.row, w, false), "\n")+1-h)
		page = h - 1
	}
	switch key {
	case "up", "k":
		*line--
	case "down", "j":
		*line++
	case "g", "home":
		*line = 0
	case "G", "end":
		*line = last
	case "pgup":
		*line -= max(1, page)
	case "pgdown":
		*line += max(1, page)
	default:
		return nil
	}
	if !m.detail {
		m.ReleaseViewport()
	}
	*line = min(last, max(0, *line))
	return nil
}

func (m Model) View(w, h int) string {
	if m.detail {
		lines := strings.Split(m.Record(m.row, w, true), "\n")
		start := min(m.offset, max(0, len(lines)-h))
		return strings.Join(lines[start:min(len(lines), start+h)], "\n")
	}
	return m.Window(w, h, m.row, m.col)
}

func (m Model) UnfocusedView(w, h int) string {
	if m.detail {
		return m.View(w, h)
	}
	return m.PassiveWindow(w, h, m.row, m.col)
}
