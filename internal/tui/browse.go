package tui

import (
	tea "charm.land/bubbletea/v2"

	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/tui/components/sidebar"
	"github.com/lealencar/lazydb/internal/tui/components/tableview"
)

type location struct {
	target sidebar.TableSelectedMsg
	view   tableview.Bookmark
}

type navigation int

const (
	browseTable navigation = iota
	followLink
	revisitRecord
	returnToRecord
)

func (m Model) currentTable() sidebar.TableSelectedMsg {
	return sidebar.TableSelectedMsg{Schema: m.tableview.Schema(), Table: m.tableview.TableName()}
}

func (m *Model) openTable(target sidebar.TableSelectedMsg) tea.Cmd {
	return m.navigate(location{target: target}, browseTable)
}

func (m *Model) navigate(dest location, way navigation) tea.Cmd {
	prev := m.currentTable()
	if way != returnToRecord && prev.Table != "" && (prev != dest.target || way != browseTable) {
		m.back = append(m.back, location{prev, m.tableview.HistoryBookmark()})
		if len(m.back) > 100 {
			m.back = m.back[1:]
		}
	}
	if way != browseTable && prev == dest.target {
		// Even a self-reference changes records. Don't paint the source
		// page underneath the destination while its request is pending.
		m.tableview = tableview.New()
	}
	m.sidebar.SelectTable(dest.target.Schema, dest.target.Table)
	m.focus(panelMain)
	m.tableview.SelectTab(tableview.TabData)
	if way == browseTable || way == followLink {
		dest.view.LoadLayout = true
	}
	cmd := m.loadView(dest.target.Schema, dest.target.Table, dest.view, true)
	if way != browseTable && !m.reducedMotion && m.cancelPage != nil {
		m.recordMove = &recordMove{back: way == returnToRecord}
	}
	return tea.Batch(cmd, m.transition())
}

func (m *Model) followRecord() tea.Cmd {
	fk, values := m.tableview.Relation()
	if fk.Table == "" {
		m.statusbar.SetStatus("No outgoing relationship")
		return nil
	}
	query, err := db.ParentQuery(fk, values)
	if err != nil {
		m.statusbar.SetStatus("No parent for a NULL or incomplete key")
		return nil
	}
	return m.navigate(location{sidebar.TableSelectedMsg{Schema: fk.Schema, Table: fk.Table}, tableview.Bookmark{Query: query}}, followLink)
}

func (m *Model) applyQuery(q db.TableQuery) tea.Cmd {
	dest := m.currentTable()
	view := m.tableview.Bookmark()
	view.Page, view.Row, view.Query, view.Cursor = 0, 0, q, db.PageCursor{}
	if len(q.Filters) > 0 {
		view.City = ""
	}
	m.focus(panelMain)
	m.tableview.SelectTab(tableview.TabData)
	return tea.Batch(m.loadView(dest.Schema, dest.Table, view, true), m.transition())
}

func (m *Model) sortColumn() tea.Cmd {
	col, ok := m.tableview.Column()
	if !ok {
		return nil
	}
	q := m.tableview.Bookmark().Query
	switch {
	case q.Sort != col:
		q.Sort, q.Desc = col, false
	case !q.Desc:
		q.Desc = true
	default:
		q.Sort, q.Desc = "", false
	}
	return m.applyQuery(q)
}
