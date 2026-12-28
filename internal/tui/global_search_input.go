package tui

import (
	"context"
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/rivo/uniseg"

	"github.com/lealencar/lazydb/internal/bookmark"
	"github.com/lealencar/lazydb/internal/render"
)

type globalSearch struct {
	globalNamesMsg
	globalMatches
	ready, loadColumns, waitingForSchemas bool
}

type globalBookmarkMsg struct {
	entry bookmark.Entry
	err   error
}

func (m *Model) openGlobalSearch() tea.Cmd {
	m.closePicker()
	m.picker = &switcher{title: "Global search", global: &globalSearch{}}
	names := m.globalNames()
	store, _ := m.bookmarkSource()
	profile := m.searchLabel()
	return m.globalRequest(5*time.Second, func(ctx context.Context) tea.Msg {
		return loadGlobalNames(ctx, names, store, profile)
	})
}

// Each request has a distinct response owner. The tab router drops cancelled
// replies even when a worker finished before the next keystroke arrived.
func (m *Model) globalRequest(timeout time.Duration, work func(context.Context) tea.Msg) tea.Cmd {
	p := m.picker
	if p.cancel != nil {
		p.cancel()
	}
	ctx, cancel := context.WithCancel(m.session)
	p.cancel, p.loading, p.note = cancel, true, ""
	p.row, p.global.globalMatches = 0, globalMatches{}
	m.beginWork(searchWork)
	return request(ctx, timeout, work)
}

func (m *Model) finishGlobalSearch(msg tea.Msg) tea.Cmd {
	p := m.picker
	if p == nil || p.global == nil {
		return nil
	}
	p.cancel()
	p.loading = false
	switch v := msg.(type) {
	case globalNamesMsg:
		p.global.globalNamesMsg, p.global.ready = v, true
		return m.filterGlobal(p.filter, p.global.loadColumns)
	case globalMatches:
		p.global.globalMatches = v
	case globalBookmarkMsg:
		if v.err != nil {
			p.note = "Bookmark unavailable"
		} else {
			m.closePicker()
			m.reviewBookmark(v.entry)
			return nil
		}
	}
	m.finishWork(searchWork, false)
	return nil
}

func (m *Model) filterGlobal(term string, load bool) tea.Cmd {
	p := m.picker
	p.filter, p.global.loadColumns = term, load
	if !p.global.ready {
		return nil // Use the latest input when the directory arrives.
	}
	names, schemas, catalog := p.global.names, m.sidebar.Schemas(), m.catalog
	p.global.waitingForSchemas = m.running&schemaWork != 0
	if p.global.waitingForSchemas {
		// Explorer retains its previous names while a refresh is pending.
		schemas = nil
	}
	timeout := 2 * time.Second
	if load {
		timeout = 15 * time.Second
	}
	return m.globalRequest(timeout, func(ctx context.Context) tea.Msg {
		return findGlobal(ctx, names, schemas, catalog, term, load)
	})
}

func (m *Model) globalSearchInput(msg tea.Msg) tea.Cmd {
	p := m.picker
	appendText := func(text string) tea.Cmd {
		return m.filterGlobal(p.filter+render.Cell(text), false)
	}
	switch v := msg.(type) {
	case tea.PasteMsg:
		return appendText(v.Content)
	case tea.KeyPressMsg:
		key := v.String()
		switch key {
		case "esc", "ctrl+k":
			m.closePicker()
		case "up", "down", "home", "end", "pgup", "pgdown":
			last := max(0, len(p.global.hits)-1)
			page := m.globalRows()
			switch key {
			case "up":
				p.row--
			case "down":
				p.row++
			case "home":
				p.row = 0
			case "end":
				p.row = last
			case "pgup":
				p.row -= page
			case "pgdown":
				p.row += page
			}
			p.row = max(0, min(last, p.row))
			p.note = ""
		case "enter":
			if !p.loading && p.row < len(p.global.hits) {
				return m.chooseGlobal(p.global.hits[p.row])
			}
		case "ctrl+u":
			return m.filterGlobal("", false)
		case "ctrl+l":
			if i, _ := splitGlobalTerm(p.filter); i == 0 || globalKinds[i] == "column" {
				return m.filterGlobal(p.filter, true)
			}
		case "tab", "shift+tab":
			i, term := splitGlobalTerm(p.filter)
			delta := 1
			if key == "shift+tab" {
				delta = -1
			}
			if kind := globalKinds[(i+delta+len(globalKinds))%len(globalKinds)]; kind != "" {
				term = kind + ":" + term
			}
			return m.filterGlobal(term, false)
		case "backspace":
			last := 0
			for g := uniseg.NewGraphemes(p.filter); g.Next(); {
				last, _ = g.Positions()
			}
			return m.filterGlobal(p.filter[:last], false)
		default:
			if v.Text != "" {
				return appendText(v.Text)
			}
		}
	}
	return nil
}

func (m *Model) chooseGlobal(h globalHit) tea.Cmd {
	p := m.picker
	switch h.kind {
	case "profile":
		i, err := m.cfg.Find(h.name)
		if err != nil || m.cfg.Connections[i].Validate() != nil {
			p.note = "Check profile in config.json"
			return nil
		}
		m.closePicker()
		cmd := m.connections()
		m.connmanager.Highlight(i)
		return cmd
	case "client":
		m.showClient(h.name)
	case "table", "view":
		m.closePicker()
		return m.openTable(h.table)
	case "column":
		return m.chooseEntry(paletteEntry{action: "column", table: h.table, value: h.name})
	case "buffer":
		w := m.tabs[h.tab]
		i := slices.IndexFunc(w.buffers, func(b *sqlBuffer) bool { return b.number == h.buffer })
		if i < 0 || w.dialog != nil || w != m.workspace && w.picker != nil {
			p.note = "Check the target tab first"
			return nil
		}
		m.closePicker()
		m.activate(h.tab)
		return m.selectBuffer(w.buffers[i])
	case "query":
		if h.bookmark != nil {
			p.global.waitingForSchemas = false
			store, _ := m.bookmarkSource()
			return m.globalRequest(5*time.Second, func(ctx context.Context) tea.Msg {
				e, err := store.Load(ctx, *h.bookmark)
				return globalBookmarkMsg{e, err}
			})
		}
		if h.client != "" {
			if h.client != m.clientName || m.pinned(m.workspace) {
				m.showClient(h.client)
				return nil
			}
			p.client = h.client
			return m.chooseClientEntry(paletteEntry{action: "client-query", value: h.value})
		}
		sql, ok := m.cfg.Snippets[h.value]
		if !ok {
			p.note = "Snippet unavailable"
			return nil
		}
		return m.chooseEntry(paletteEntry{action: "snippet", value: sql})
	case "report":
		if h.client != "" {
			p.client = h.client
			return m.chooseClientEntry(paletteEntry{action: "client-report", value: h.value})
		}
		return m.chooseEntry(paletteEntry{action: "report", value: h.value})
	}
	return nil
}
