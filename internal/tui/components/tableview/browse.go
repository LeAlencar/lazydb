package tableview

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/theme"
	"github.com/lealencar/lazydb/internal/tui/components"
)

// Bookmark is a small, immutable navigation snapshot. Returning to a table
// requests fresh rows instead of retaining an entire page per history entry.
type Bookmark struct {
	Query             db.TableQuery
	Page, Row, Column int
	Pin, City         string
}

func (m Model) Bookmark() Bookmark {
	if m.pending != nil {
		return *m.pending
	}
	row, col := m.grids[TabData].Cursor()
	return Bookmark{Query: m.query, Page: m.currentPage, Row: row, Column: col, Pin: m.pinned, City: m.filter}
}

func (m *Model) Begin(view Bookmark, recount bool) {
	m.pending = &view
	m.query, m.pinned = view.Query, view.Pin
	m.currentPage = view.Page
	if recount {
		m.totalRows = 0
	}
}

func (m *Model) Restore(view Bookmark, cities map[string]string) {
	if view.City != "" && cities != nil {
		m.FilterOrders(cities, view.City)
	}
	m.grids[TabData].SetCursor(view.Row, view.Column)
}

func (m *Model) SelectHeader(x int) bool {
	if !m.DataActive() {
		return false
	}
	g := &m.grids[TabData]
	if g.Detail() {
		return false
	}
	row, col := g.Cursor()
	c, ok := g.HeaderAt(x, m.width-1, col)
	if ok {
		g.SetCursor(row, c)
	}
	return ok
}

func (m Model) Column() (string, bool) {
	if !m.DataActive() {
		return "", false
	}
	g := m.grids[TabData]
	_, col := g.Cursor()
	return g.Data.Columns[col], true
}

func (m Model) criteriaFooter(width int, position string) string {
	var fields []string
	for _, f := range m.query.Filters {
		s := render.Cell(f.Column)
		if f.Null {
			s += " IS NULL"
		} else {
			s += " = " + render.Cell(fmt.Sprintf("%q", f.Value))
		}
		fields = append(fields, s)
	}
	if m.query.Sort != "" {
		arrow := theme.Symbol(" ↑", " asc")
		if m.query.Desc {
			arrow = theme.Symbol(" ↓", " desc")
		}
		fields = append(fields, render.Cell(m.query.Sort)+arrow)
	}
	reset := "esc clear"
	if width < 30 {
		reset = "esc"
	}
	label := ansi.Truncate(strings.Join(fields, "  ·  "), max(1, width-len(reset)-2), "…")
	return components.Across(width, components.Across(width-len(reset)-2, label, position), reset)
}
