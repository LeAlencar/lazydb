package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/objectsearch"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/theme"
	"github.com/lealencar/lazydb/internal/tui/components/sidebar"
	"github.com/lealencar/lazydb/internal/tui/components/tableview"
)

func (w *workspace) breadcrumbs(room int) string {
	if len(w.back) == 0 || w.pool == nil {
		return ansi.Truncate(w.title(), room, "…")
	}
	sep := theme.Symbol(" › ", " > ")
	trail := render.Cell(w.tableview.Schema() + "." + w.tableview.TableName())
	for i := len(w.back) - 1; i >= 0; i-- {
		name := render.Cell(w.back[i].target.Table)
		if ansi.StringWidth(name+sep+trail) > room {
			if ansi.StringWidth("…"+sep+trail) <= room {
				trail = "…" + sep + trail
			}
			break
		}
		trail = name + sep + trail
	}
	if label := render.Cell(w.pool.Database()) + " / " + trail; ansi.StringWidth(label) <= room {
		trail = label
	}
	return ansi.Truncate(trail, room, "…")
}

func (m *Model) showTrail() {
	if len(m.back) == 0 {
		m.statusbar.SetStatus("No previous table")
		return
	}
	p := &switcher{title: "Jump back"}
	for i := len(m.back) - 1; i >= 0; i-- {
		dest := m.back[i]
		p.add(paletteEntry{title: render.Cell(dest.target.Schema + "." + dest.target.Table),
			detail: fmt.Sprintf("page %d · row %d", dest.view.Page+1, dest.view.Row+1), action: "back", tab: i})
	}
	m.picker = p
}

func (m *Model) goBack(i int) tea.Cmd {
	if i < 0 || i >= len(m.back) {
		return nil
	}
	prev := m.back[i]
	clear(m.back[i:])
	m.back = m.back[:i]
	return m.navigate(prev, false)
}

func (p *switcher) add(e paletteEntry) {
	p.source = append(p.source, e)
	p.labels = append(p.labels, e.title+" "+e.detail)
}

type pickerResult struct {
	target  *switcher
	entries []paletteEntry
	note    string
}

func (m *Model) finishPicker(msg pickerResult) {
	p := msg.target
	if p == nil || p != m.picker {
		return
	}
	p.loading = false
	p.note = msg.note
	p.entries, p.source, p.labels = nil, []paletteEntry{}, nil
	for _, e := range msg.entries {
		p.add(e)
	}
}

func (m *Model) showChildren() tea.Cmd {
	g, _ := m.tableview.Record()
	if m.pool == nil || g.Data == nil || len(g.Data.Rows) == 0 {
		m.notify("Child records", "Select a row in the table first.")
		return nil
	}
	t, pool := m.currentTable(), m.pool
	ctx, cancel := context.WithCancel(m.session)
	p := &switcher{title: "Child records · " + render.Cell(t.Schema+"."+t.Table), loading: true, cancel: cancel, source: []paletteEntry{}}
	m.picker = p
	return request(ctx, 15*time.Second, func(ctx context.Context) tea.Msg {
		keys, err := db.Incoming(ctx, pool, t.Schema, t.Table)
		msg := pickerResult{target: p}
		if err != nil {
			msg.note = "Cannot read relationships · " + render.Cell(err.Error())
			return msg
		}
		if len(keys) == 0 {
			msg.note = "No visible incoming foreign keys · esc close"
		}
		for i, key := range keys {
			name := key.Schema + "." + key.Table + " (" + strings.Join(key.References, ", ") + ")"
			msg.entries = append(msg.entries, paletteEntry{title: render.Cell(name), detail: render.Cell(key.Name), action: "child", relation: &keys[i]})
		}
		return msg
	})
}

func (m *Model) followChild(key db.ForeignKey) tea.Cmd {
	g, _ := m.tableview.Record()
	row, _ := g.Cursor()
	query, err := db.ChildQuery(key, g.Data, row)
	if err != nil {
		m.notify("Child records", err.Error())
		return nil
	}
	return m.navigate(location{target: sidebar.TableSelectedMsg{Schema: key.Schema, Table: key.Table}, view: tableview.Bookmark{Query: query}}, true)
}

func (m *Model) filterPicker(term string) tea.Cmd {
	if m.picker.commands() {
		switch {
		case strings.HasPrefix(term, "#"):
			return m.openCatalog(term[1:])
		case strings.HasPrefix(term, "@"):
			m.closePicker()
			cmd := m.openHistory()
			if m.picker != nil {
				m.picker.filter = term[1:]
			}
			return cmd
		}
	}
	if m.picker.catalog {
		return m.openCatalog(term)
	}
	m.picker.filter, m.picker.row = term, 0
	return nil
}

// Each changed term invalidates both the timer and any ongoing metadata reads.
// Searching commands or scrolling never issues database queries.
func (m *Model) openCatalog(term string) tea.Cmd {
	m.closePicker()
	p := &switcher{title: "Search catalog", catalog: true, filter: term}
	m.picker = p
	pool := m.pool
	if pool == nil {
		p.note = "Not connected · esc close"
		return nil
	}
	if strings.TrimSpace(term) == "" {
		p.note = "Type a name to load metadata · esc close"
		return nil
	}
	owner, cancel := context.WithCancel(m.session)
	p.cancel, p.loading = cancel, true
	return request(owner, 15*time.Second, func(ctx context.Context) tea.Msg {
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(200 * time.Millisecond):
		}
		result, err := objectsearch.Find(ctx, pool, "", term, 100)
		msg := pickerResult{target: p}
		if err != nil {
			msg.note = "Search failed · " + render.Cell(err.Error())
			return msg
		}
		switch {
		case result.Truncated && result.Partial:
			msg.note = "Partial catalog · first 100 matches"
		case result.Partial:
			msg.note = "Partial catalog · some metadata skipped"
		case result.Truncated:
			msg.note = "First 100 matches · refine your search"
		}
		for _, match := range result.Matches {
			title, action := match.Schema+"."+match.Table, "table"
			if match.Kind == "column" || match.Kind == "index" {
				title, action = title+"."+match.Name, match.Kind
			}
			msg.entries = append(msg.entries, paletteEntry{title: render.Cell(title), detail: match.Kind, action: action, value: match.Name,
				table: sidebar.TableSelectedMsg{Schema: match.Schema, Table: match.Table}})
		}
		return msg
	})
}

type objectFocus struct{ kind, name string }

func (m *Model) openObject(e paletteEntry) tea.Cmd {
	if e.table == m.currentTable() && m.selectObject(objectFocus{e.action, e.value}) {
		return m.move("right")
	}
	cmd := m.openTable(e.table)
	m.jump = objectFocus{e.action, e.value}
	if e.action == "index" {
		m.tableview.SelectTab(tableview.TabIndexes)
	}
	return cmd
}

func (m *Model) selectObject(f objectFocus) bool {
	if f.kind == "index" {
		return m.tableview.FocusIndex(f.name)
	}
	return m.tableview.FocusColumn(f.name)
}

func (m *Model) focusObject(kind string) {
	if m.jump.kind == kind {
		m.selectObject(m.jump)
		m.jump = objectFocus{}
	}
}
