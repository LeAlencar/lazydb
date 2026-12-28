// Package grid shares keyboard navigation between table and SQL results.
package grid

import (
	"fmt"

	tea "charm.land/bubbletea/v2"
	"github.com/atotto/clipboard"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/render"
)

type CopiedMsg struct{ Value string }
type CopyErrMsg struct{ Err error }

type Model struct {
	render.Grid
	RowOffset int // absolute position of the first row in a paged file
	row, col  int
	record    recordState
}

func New(data *db.QueryResult) Model {
	return Model{Grid: render.NewGrid(data)}
}

func (m Model) Detail() bool { return m.record.open }

func (m Model) Cursor() (int, int) { return m.row, m.col }

// GridCursor is the cell to restore when leaving detail or reloading a page.
// A hidden record field has no cell in the current grid layout.
func (m Model) GridCursor() (int, int) {
	if m.Detail() && m.ColumnPosition(m.col) < 0 {
		return m.row, m.record.visible
	}
	return m.Cursor()
}

func (m *Model) SetCursor(row, col int) {
	if m.Data == nil {
		return
	}
	m.ReleaseViewport()
	m.row = max(0, min(row, len(m.Data.Rows)-1))
	m.col = max(0, min(col, len(m.Data.Columns)-1))
	if m.Detail() {
		m.record.offset = 0
		if m.ColumnPosition(m.col) >= 0 {
			m.record.visible = m.col
		}
	}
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
	m.record = recordState{}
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
	if m.Detail() {
		return fmt.Sprintf("field %d/%d  ·  y copy", m.col+1, len(m.Data.Columns))
	}
	pos := fmt.Sprintf("row %d/%d  ·  col %d/%d", m.row+1, len(m.Data.Rows), m.ColumnPosition(m.col)+1, m.ColumnCount())
	if hidden := len(m.Data.Columns) - m.ColumnCount(); hidden > 0 {
		pos += fmt.Sprintf("  ·  %d hidden", hidden)
	}
	return pos
}

// Click selects a visible data cell using zero-based grid coordinates.
func (m *Model) Click(x, y, w, h int) bool {
	if m.Detail() {
		return false
	}
	row, col, ok := m.CellAt(x, y, w, h, m.row, m.col)
	if ok {
		m.SetCursor(row, col)
	}
	return ok
}

// Wheel receives coordinates relative to the grid body. Horizontal scrolling
// compares rows only in record detail, never inside a field search.
func (m *Model) Wheel(button tea.MouseButton, x, y, w, h int) {
	if m.FindingField() || x < 0 || x >= w || y < 0 || y >= h {
		return
	}
	switch button {
	case tea.MouseWheelUp:
		m.Key("up", w, h)
	case tea.MouseWheelDown:
		m.Key("down", w, h)
	case tea.MouseWheelLeft:
		if m.Detail() {
			m.Key("left", w, h)
		}
	case tea.MouseWheelRight:
		if m.Detail() {
			m.Key("right", w, h)
		}
	}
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
	if m.Detail() {
		return m.recordKey(key, w, h)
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
		m.record = recordState{open: true, visible: m.col}
		return nil
	}
	if key == "y" {
		value, _ := m.Selected()
		return Copy(value)
	}
	line, last, page := &m.row, len(m.Data.Rows)-1, m.PageRows(h)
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
	m.ReleaseViewport()
	*line = min(last, max(0, *line))
	return nil
}

func (m Model) View(w, h int) string {
	if m.Detail() {
		return m.recordView(w, h)
	}
	return m.Window(w, h, m.row, m.col)
}

func (m Model) UnfocusedView(w, h int) string {
	if m.Detail() {
		return m.View(w, h)
	}
	return m.PassiveWindow(w, h, m.row, m.col)
}
