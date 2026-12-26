package tui

import (
	"slices"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/tui/components"
	"github.com/lealencar/lazydb/internal/tui/components/sidebar"
	"github.com/lealencar/lazydb/internal/tui/components/tableview"
)

type location struct {
	target sidebar.TableSelectedMsg
	view   tableview.Bookmark
}

func (m Model) currentTable() sidebar.TableSelectedMsg {
	return sidebar.TableSelectedMsg{Schema: m.tableview.Schema(), Table: m.tableview.TableName()}
}

func (m *Model) openTable(target sidebar.TableSelectedMsg) tea.Cmd {
	return m.navigate(location{target: target}, m.currentTable() != target)
}

func (m *Model) navigate(dest location, remember bool) tea.Cmd {
	prev := m.currentTable()
	if remember && prev.Table != "" {
		m.back = append(m.back, location{prev, m.tableview.Bookmark()})
		if len(m.back) > 100 {
			m.back = m.back[1:]
		}
	}
	m.sidebar.SelectTable(dest.target.Schema, dest.target.Table)
	m.focus(panelMain)
	m.tableview.SelectTab(tableview.TabData)
	return tea.Batch(m.loadView(dest.target.Schema, dest.target.Table, dest.view, true), m.transition())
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
	return m.navigate(location{sidebar.TableSelectedMsg{Schema: fk.Schema, Table: fk.Table}, tableview.Bookmark{Query: query}}, true)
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

func (m *Model) addFilter(f db.Filter) tea.Cmd {
	q := m.tableview.Bookmark().Query
	// History and in-flight database requests may share the previous slice.
	q.Filters = slices.DeleteFunc(slices.Clone(q.Filters), func(old db.Filter) bool { return old.Column == f.Column })
	q.Filters = append(q.Filters, f)
	return m.applyQuery(q)
}

func (m *Model) filterSelected() tea.Cmd {
	name, ok := m.tableview.Column()
	g, _ := m.tableview.Record()
	if !ok || g.Data == nil || len(g.Data.Rows) == 0 {
		return nil
	}
	row, col := g.Cursor()
	return m.addFilter(db.Filter{Column: name, Value: g.Data.Rows[row][col], Null: g.Data.IsNull(row, col)})
}

type columnFilter struct {
	column string
	input  textinput.Model
}

func (m *Model) startFilter() tea.Cmd {
	name, ok := m.tableview.Column()
	if !ok {
		return nil
	}
	m.focus(panelMain)
	input := textinput.New()
	components.StyleFilter(&input)
	input.Prompt = ""
	input.Placeholder = "exact value"
	input.SetVirtualCursor(true)
	styles := input.Styles()
	styles.Cursor.Blink = false
	input.SetStyles(styles)
	m.filter = &columnFilter{name, input}
	return tea.Batch(m.filter.input.Focus(), m.transition())
}

func (m *Model) editFilter(msg tea.Msg) tea.Cmd {
	f := m.filter
	if k, ok := msg.(tea.KeyPressMsg); ok {
		switch k.String() {
		case "ctrl+c":
			return tea.Quit
		case "esc":
			m.filter = nil
			return nil
		case "enter", "ctrl+n":
			m.filter = nil
			return m.addFilter(db.Filter{Column: f.column, Value: f.input.Value(), Null: k.String() == "ctrl+n"})
		}
	}
	_, _, space := m.filterLayout()
	f.input.SetWidth(space - 1)
	var cmd tea.Cmd
	f.input, cmd = f.input.Update(msg)
	return cmd
}

func (m Model) filterLayout() (prompt, hint string, space int) {
	prompt = " " + components.Title(ansi.Truncate(render.Cell(m.filter.column), min(m.width/3, 32), "…")+" = ")
	hint = "  enter apply  ctrl+n NULL  esc cancel "
	if m.width < 65 {
		hint = "  ^N NULL "
	}
	return prompt, hint, max(3, m.width-ansi.StringWidth(prompt+hint)-2)
}

func (m Model) filterFooter() string {
	prompt, hint, space := m.filterLayout()
	input := m.filter.input
	// Include the virtual cursor and recompute the visible range after a resize.
	input.SetWidth(space - 1)
	input.SetCursor(input.Position())
	return components.Across(m.width, prompt+ansi.Truncate(input.View(), space, "…"), components.Muted(hint))
}
