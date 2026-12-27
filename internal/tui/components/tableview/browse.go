package tableview

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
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
	Projection        *render.Projection
	record            *recordIdentity
	// Fresh opens may use saved defaults. A session owns even an empty pin.
	LoadLayout, SessionPin bool
}

func (m Model) Bookmark() Bookmark {
	if m.pending != nil {
		view := *m.pending
		view.record = nil // filters and new pages don't target the historical row
		return view
	}
	row, col := m.grids[TabData].GridCursor()
	return Bookmark{
		Query: m.query, Cursor: m.cursor, Page: m.currentPage, Row: row, Column: col,
		Pin: m.pinned, City: m.filter, Projection: m.grids[TabData].Projection(),
	}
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

func (m *Model) Restore(view Bookmark, cities map[string]string) bool {
	if view.City != "" && cities != nil {
		m.FilterOrders(cities, view.City)
	}
	m.grids[TabData].SetProjection(view.Projection)
	if view.record != nil && !m.locateRecord(&view) {
		return false
	}
	m.grids[TabData].SetCursor(view.Row, view.Column)
	return true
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

// PreviewSQL uses the loaded table metadata, so opening the preview never
// starts an additional catalog or data request.
func (m Model) PreviewSQL(pool db.Backend) (string, []any, error) {
	return m.query.Preview(pool, m.schema, m.tableName, m.columns)
}

func (m Model) FullRead(pool db.Backend) (*db.TableRead, error) {
	if m.filter != "" {
		return nil, errors.New("local demo city filter")
	}
	return m.query.FullRead(pool, m.schema, m.tableName, m.columns)
}

func FilterLabel(f db.Filter) string {
	label := render.Cell(f.Column) + " " + f.Operator()
	switch {
	case f.Null || f.Op == db.OpNotNull:
		return label
	case f.Op == db.OpBetween || f.Op == db.OpIn:
		values := make([]string, len(f.Values))
		for i, v := range f.Values {
			values[i] = strconv.Quote(v)
		}
		if f.Op == db.OpBetween {
			return label + " " + strings.Join(values, " AND ")
		}
		return label + " (" + strings.Join(values, ", ") + ")"
	default:
		return label + " " + strconv.Quote(f.Value)
	}
}

func (m Model) criteriaFooter(width int, position string) string {
	var fields []string
	for _, f := range m.query.Filters {
		fields = append(fields, FilterLabel(f))
	}
	if m.query.Sort != "" {
		arrow := theme.Symbol(" ↑", " asc")
		if m.query.Desc {
			arrow = theme.Symbol(" ↓", " desc")
		}
		fields = append(fields, render.Cell(m.query.Sort)+arrow)
	}
	reset := "esc clear"
	if n := len(m.query.Filters); n > 1 && width >= 58 {
		reset = fmt.Sprintf("%d filters  esc clear", n)
	} else if width < 30 {
		reset = "esc"
	}
	space := max(1, width-len(reset)-2)
	budget := space
	if n := ansi.StringWidth(position); n > 0 && n+20 <= space {
		budget -= n + 2
	}
	label := ansi.Truncate(strings.Join(fields, "  ·  "), budget, "…")
	return components.Across(width, components.Across(space, label, position), reset)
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
