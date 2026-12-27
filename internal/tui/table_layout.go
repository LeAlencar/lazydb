package tui

import (
	"slices"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/tui/components/tableview"
)

// Never infer a saved profile from a DSN. Two names can resolve to the same
// server, and a one-off connection must never inherit either user's layout.
func (m Model) tableLayoutStore() (layoutStore, error) {
	if !m.cfg.RememberLayouts || m.pool == nil || m.profileName == "" || m.dsn == db.DemoDSN {
		return layoutStore{}, nil
	}
	if _, ok := m.savedProfile(m.profileName); !ok {
		return layoutStore{}, nil
	}
	target := m.targetKey()
	t := m.currentTable()
	if target == "" || t.Schema == "" || t.Table == "" {
		return layoutStore{}, nil
	}
	path, err := config.Path()
	if err != nil {
		return layoutStore{}, err
	}
	return newLayoutStore(path, target, m.pool.Database(), t.Schema, t.Table), nil
}

func (m *Model) togglePin() {
	if m.tableview.DataActive() {
		m.tableview.TogglePin()
		m.saveTableLayout()
	}
}

func (m *Model) resetTableLayout() {
	if g := m.tableview.ColumnGrid(); g != nil {
		_, col := g.Cursor()
		m.tableview.ApplyLayout(nil, -1, col)
		m.saveTableLayout()
	}
}

// Save only explicit user changes. Loading a page, jumping to a hidden
// search hit, closing a tab and quitting never publish the grid by accident.
func (m *Model) saveTableLayout() {
	s, err := m.tableLayoutStore()
	if s.path != "" {
		g := m.tableview.ColumnGrid()
		var layout *savedLayout
		if g.Projection() != nil || g.Pinned() >= 0 {
			layout, err = s.snapshot(g.Data.Columns, g.ColumnOrder(), g.Pinned())
		}
		if err == nil {
			err = s.write(layout)
		}
	}
	if err != nil {
		m.statusbar.SetStatus("Column layout save failed")
	}
}

func (m *Model) restoreTableLayout(view tableview.Bookmark) {
	if !m.cfg.RememberLayouts {
		return
	}
	g, _ := m.tableview.Record()
	drifted := view.Projection != nil && g.Projection() == nil
	if g.Data == nil || !view.LoadLayout && !drifted {
		return
	}
	s, err := m.tableLayoutStore()
	if err != nil {
		m.statusbar.SetStatus("Column layout unavailable")
		return
	}
	if s.path == "" {
		return
	}
	var layout *savedLayout
	column := -1
	if view.LoadLayout {
		layout, err = s.read()
	} else {
		// Header drift invalidated a bookmark's ordinals. Reconcile this
		// tab's own snapshot, even if another tab saved a newer default.
		names, order := view.Projection.Snapshot()
		layout, err = s.snapshot(names, order, slices.Index(names, view.Pin))
		if view.Column >= 0 && view.Column < len(names) {
			column = slices.Index(g.Data.Columns, names[view.Column])
		}
	}
	if err != nil {
		m.statusbar.SetStatus("Column layout unavailable")
		return
	}
	if layout == nil {
		return
	}
	order, pin := s.match(layout, g.Data.Columns)
	if view.SessionPin {
		pin = g.Pinned()
	}
	m.tableview.ApplyLayout(order, pin, column)
}
