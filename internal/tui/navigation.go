package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/theme"
	"github.com/lealencar/lazydb/internal/tui/components/sidebar"
	"github.com/lealencar/lazydb/internal/tui/components/tableview"
)

func (w *workspace) breadcrumbs(room int) string {
	if w.clientName != "" {
		return w.clientBreadcrumb(room)
	}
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
	return m.navigate(prev, returnToRecord)
}

func (m *Model) showChildren() tea.Cmd {
	g, _ := m.tableview.Record()
	if m.pool == nil || g.Data == nil || len(g.Data.Rows) == 0 {
		m.notify("Child records", "Select a row in the table first.")
		return nil
	}
	t, catalog := m.currentTable(), m.metadata()
	ctx, cancel := context.WithCancel(m.catalogCtx)
	p := &switcher{title: "Child records · " + render.Cell(t.Schema+"."+t.Table), loading: true, cancel: cancel, source: []paletteEntry{}}
	m.picker = p
	m.beginWork(searchWork)
	return request(ctx, 15*time.Second, func(ctx context.Context) tea.Msg {
		keys, err := catalog.Incoming(ctx, t.Schema, t.Table)
		msg := pickerResult{target: p}
		if err != nil {
			msg.failed = true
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
	return m.navigate(location{target: sidebar.TableSelectedMsg{Schema: key.Schema, Table: key.Table}, view: tableview.Bookmark{Query: query}}, followLink)
}
