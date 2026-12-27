package tableview

import (
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/render"
)

// Each timer owns one mark, even if a later edit lands at the same coordinates.
type EditExpiredMsg struct{ mark *render.CellHighlight }

func (m *Model) HighlightEdit(edit *db.CellEdit) tea.Cmd {
	g := &m.grids[TabData]
	row, col, ok := edit.Locate(g.Data, m.columns)
	if !ok || g.ColumnPosition(col) < 0 {
		return nil
	}
	mark := &render.CellHighlight{Row: row, Column: col}
	g.EditHighlight = mark
	return tea.Tick(750*time.Millisecond, func(time.Time) tea.Msg {
		return EditExpiredMsg{mark}
	})
}

func (m *Model) ExpireEdit(msg EditExpiredMsg) {
	if g := &m.grids[TabData]; g.EditHighlight == msg.mark {
		g.EditHighlight = nil
	}
}
