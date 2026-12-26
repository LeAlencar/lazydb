package tableview

import (
	"fmt"
	"slices"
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
	Cursor            db.PageCursor
	Page, Row, Column int
	Pin, City         string
}

func (m Model) Bookmark() Bookmark {
	if m.pending != nil {
		return *m.pending
	}
	row, col := m.grids[TabData].Cursor()
	return Bookmark{Query: m.query, Cursor: m.cursor, Page: m.currentPage, Row: row, Column: col, Pin: m.pinned, City: m.filter}
}

// PageBookmark retains the entry boundary on refresh and computes a new
// boundary only for adjacent pages. Returning to the first page starts fresh.
func (m Model) PageBookmark(page int) Bookmark {
	view := m.Bookmark()
	if page == view.Page {
		return view
	}
	delta := page - view.Page
	view.Page, view.Row, view.Cursor = page, 0, db.PageCursor{}
	if page > 0 && m.pending == nil && (delta == 1 || delta == -1) {
		view.Cursor = view.Query.Cursor(m.columns, m.source, delta < 0)
	}
	return view
}

func (m *Model) Begin(view Bookmark, recount bool) {
	m.pending = &view
	m.cursor = view.Cursor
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

// EditKey identifies the row in the confirmation prompt. EditCell validates
// the key again inside the transaction, using fresh catalog metadata.
func (m Model) EditKey() (string, bool) {
	g, _ := m.Record()
	if !m.DataActive() || g.Data == nil || len(g.Data.Rows) == 0 {
		return "", false
	}
	row, col := g.Cursor()
	if g.Data.IsBinary(row, col) {
		return "", false
	}
	var fields []string
	for _, c := range m.columns {
		if !c.IsPrimary {
			continue
		}
		i := slices.Index(g.Data.Columns, c.Name)
		if i < 0 || i == col || g.Data.IsNull(row, i) || g.Data.IsBinary(row, i) {
			return "", false
		}
		fields = append(fields, fmt.Sprintf("%s = %q", render.Cell(c.Name), g.Data.Rows[row][i]))
	}
	return strings.Join(fields, ", "), len(fields) > 0
}
