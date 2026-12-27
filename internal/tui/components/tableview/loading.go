package tableview

import (
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/theme"
	"github.com/lealencar/lazydb/internal/tui/components"
)

type loadState struct {
	loading   bool
	skeleton  *render.Grid
	cancelled bool
	err       string
}

func (s loadState) Loading() bool         { return s.loading }
func (s loadState) ShowingSkeleton() bool { return s.skeleton != nil }
func (s loadState) Blocked() bool         { return s.loading || s.cancelled || s.err != "" }

func (m *Model) CancelLoading() {
	m.loadState = loadState{cancelled: true}
}

// ShowSkeleton freezes the best available column measurements at the delay.
// The temporary layout never replaces a grid or participates in hit testing.
func (m *Model) ShowSkeleton(columns []db.ColumnInfo) {
	if !m.loading || m.skeleton != nil {
		return
	}
	g := m.grids[TabData].Grid
	if g.Data == nil && len(columns) > 0 {
		names := make([]string, len(columns))
		for i, column := range columns {
			names[i] = column.Name
		}
		g = render.NewGrid(&db.QueryResult{Columns: names})
	}
	m.applyColumns(&g)
	m.skeleton = &g
}

func (m Model) loadingView(w, h int) (string, string) {
	if m.skeleton == nil {
		// Keep the same table's previous page still during a quick refresh.
		// SetLoading discards these grids when the target changes.
		if m.activeTab == TabData {
			return m.grids[TabData].UnfocusedView(w, h), ""
		}
		return "", ""
	}
	footer := theme.Symbol("Loading…", "Loading...")
	g, col := *m.skeleton, m.Bookmark().Column
	switch m.activeTab {
	case TabStructure:
		g, col = render.NewGrid(render.Columns(nil)), 0
	case TabIndexes:
		g, col = render.NewGrid(render.Indexes(nil)), 0
	case TabLinks:
		return components.Muted(" Reading catalog…"), ""
	}
	if g.Data != nil && len(g.Data.Rows) > 0 {
		h = min(h, len(g.Data.Rows)+1)
	}
	return g.Skeleton(w, h, col), footer
}
