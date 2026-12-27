package tui

import (
	"context"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/history"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/tui/components/sidebar"
)

type objectFavorites struct {
	store  history.ObjectStore
	stars  map[db.TableInfo]bool
	saving bool
}

// Resolve this after connection, when both the chosen profile (including a
// duplicate tab's inherited name) and the backend's catalog are known.
func (m *Model) initFavorites() tea.Cmd {
	path, _ := config.Path()
	target := sessionTarget(m.profileName, m.dsn, m.ssh)
	if m.dsn == db.DemoDSN {
		target = "demo:" + m.profileName
	}
	m.favorites.store = history.NewObjectStore(path, target, m.pool.Database())
	return m.readFavorites(nil)
}

func objectEntry(t db.TableInfo) paletteEntry {
	kind := "table"
	if t.IsView {
		kind = "view"
	}
	return paletteEntry{title: render.Cell(t.Schema + "." + t.Name), detail: kind, action: "table",
		table: sidebar.TableSelectedMsg{Schema: t.Schema, Table: t.Name}, isView: t.IsView}
}

func (e paletteEntry) object() db.TableInfo {
	return db.TableInfo{Schema: e.table.Schema, Name: e.table.Table, IsView: e.isView}
}

func (m Model) focusedObject() (db.TableInfo, bool) {
	target := m.currentTable()
	if m.activePanel == panelSidebar {
		target, _ = m.sidebar.SelectedTable()
	}
	if target.Table == "" || m.activePanel == panelQuery {
		return db.TableInfo{}, false
	}
	for _, s := range m.sidebar.Schemas() {
		if s.Name != target.Schema {
			continue
		}
		for _, t := range s.Tables {
			if t.Name == target.Table {
				t.Schema = s.Name
				return t, true
			}
		}
	}
	return db.TableInfo{}, false
}

func (m *Model) openFavorites(term string) tea.Cmd {
	m.closePicker()
	p := &switcher{title: "Favorites", favorites: true, filter: term, source: []paletteEntry{}}
	m.picker = p
	if m.pool == nil {
		p.note = "Not connected · esc close"
		return nil
	}
	p.loading = true
	m.beginWork(searchWork)
	return m.readFavorites(p)
}

type favoritesResult struct {
	picker              *switcher
	objects             []db.TableInfo
	queries             []history.Entry
	objectErr, queryErr error
}

func (m *Model) readFavorites(p *switcher) tea.Cmd {
	store, queries := m.favorites.store, m.queries
	return request(m.session, 5*time.Second, func(context.Context) tea.Msg {
		result := favoritesResult{picker: p}
		result.objects, result.objectErr = store.List()
		if p != nil {
			result.queries, result.queryErr = queries.Search("")
		}
		return result
	})
}

func (m *Model) finishFavorites(msg favoritesResult) {
	p := msg.picker
	if p == nil && m.favorites.stars != nil || p != nil && m.picker != p {
		return
	}
	if msg.objectErr == nil {
		m.favorites.stars = make(map[db.TableInfo]bool, len(msg.objects))
		for _, t := range msg.objects {
			m.favorites.stars[t] = true
		}
	}
	if p == nil {
		m.invalidateCommands()
		return
	}
	p.loading = false
	m.finishWork(searchWork, msg.objectErr != nil || msg.queryErr != nil)
	visible := make(map[db.TableInfo]bool)
	for _, s := range m.sidebar.Schemas() {
		for _, t := range s.Tables {
			t.Schema = s.Name
			if m.favorites.stars[t] {
				visible[t] = true
			}
		}
	}
	p.entries = nil
	for _, t := range msg.objects {
		e := objectEntry(t)
		if !visible[t] {
			e.detail += " · unavailable"
		}
		p.add(e)
	}
	for _, q := range msg.queries {
		if q.Favorite {
			p.add(paletteEntry{title: render.Cell(strings.Join(strings.Fields(q.Query), " ")), detail: "SQL", action: "restore", value: q.Query})
		}
	}
	switch {
	case msg.objectErr != nil:
		p.note = "Cannot read private favorites.db"
	case msg.queryErr != nil:
		p.note = "SQL history unavailable"
	case len(p.source) == 0:
		p.note = "Ctrl+S stars a table or view in the palette"
	}
}

type favoriteChange struct {
	picker *switcher
	entry  paletteEntry
	star   bool
	err    error
}

func (m *Model) starEntry(e paletteEntry) tea.Cmd {
	p, store, queries := m.picker, m.favorites.store, m.queries
	group := p != nil && p.favorites
	if m.favorites.saving || group && p.cancel != nil {
		return nil
	}
	switch e.action {
	case "table", "star":
		if m.favorites.stars == nil {
			m.statusbar.SetStatus("Favorites unavailable")
			return nil
		}
	case "restore":
		if !group {
			return nil
		}
	default:
		return nil
	}
	star := !group && !m.favorites.stars[e.object()]
	m.favorites.saving = true
	return request(m.session, 5*time.Second, func(context.Context) tea.Msg {
		var err error
		if e.action == "restore" {
			err = queries.Unstar(e.value)
		} else {
			err = store.Set(e.object(), star)
		}
		return favoriteChange{p, e, star, err}
	})
}

func (m *Model) finishFavoriteChange(msg favoriteChange) tea.Cmd {
	m.favorites.saving = false
	p := msg.picker
	if msg.err != nil {
		if p != nil && m.picker == p {
			p.note = "Cannot save favorite"
		} else {
			m.statusbar.SetStatus("Cannot save favorite")
		}
		return nil
	}
	if msg.entry.action != "restore" {
		for _, w := range m.tabs {
			if w.favorites.store != m.favorites.store || w.favorites.stars == nil {
				continue
			}
			if msg.star {
				w.favorites.stars[msg.entry.object()] = true
			} else {
				delete(w.favorites.stars, msg.entry.object())
			}
			w.invalidateCommands()
		}
	}
	if p := m.picker; p != nil && p.favorites {
		return m.openFavorites(p.filter)
	}
	if msg.star {
		m.statusbar.SetStatus("Added to favorites")
	} else {
		m.statusbar.SetStatus("Removed from favorites")
	}
	return nil
}

type checkedFavorite struct {
	picker *switcher
	entry  paletteEntry
	found  bool
}

// A stale sidebar can refer to a different object after a rename or a
// table-to-view replacement. Recheck the raw identity before browsing rows.
func (m *Model) checkFavorite(object db.TableInfo) tea.Cmd {
	p, pool := m.picker, m.pool
	if p.cancel != nil || m.favorites.saving {
		return nil
	}
	owner, cancel := context.WithCancel(m.session)
	p.cancel, p.note = cancel, "Checking catalog…"
	m.beginWork(searchWork)
	return request(owner, 15*time.Second, func(ctx context.Context) tea.Msg {
		tables, err := pool.ListTables(ctx, object.Schema)
		return checkedFavorite{p, objectEntry(object), err == nil && slices.Contains(tables, object)}
	})
}

func (m *Model) finishFavoriteCheck(msg checkedFavorite) tea.Cmd {
	p := msg.picker
	if p != m.picker {
		return nil
	}
	m.finishWork(searchWork, !msg.found)
	if !msg.found {
		p.cancel()
		p.cancel = nil
		p.note = "Unavailable · ctrl+s remove"
		return nil
	}
	m.closePicker()
	return m.openTable(msg.entry.table)
}
