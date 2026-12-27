package tui

import (
	"context"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/lealencar/lazydb/internal/history"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/theme"
)

type historyResult struct {
	picker *switcher
	rows   []history.Entry
	err    error
}

func (m *Model) openHistory() tea.Cmd {
	if !m.cfg.History {
		m.notify("SQL history", "History is off. Set \"history\": true in config.json to save SQL as plain text on this device.")
		return nil
	}
	m.picker = &switcher{history: true, source: []paletteEntry{}}
	return m.updateHistory("", "")
}

func (m *Model) updateHistory(action, sql string) tea.Cmd {
	p, store := m.picker, m.queries
	p.loading = true
	m.beginWork(searchWork)
	return request(m.session, 5*time.Second, func(context.Context) tea.Msg {
		var err error
		switch action {
		case "ctrl+s":
			err = store.Toggle(sql)
		case "ctrl+d":
			err = store.Delete(sql)
		}
		var rows []history.Entry
		if err == nil {
			rows, err = store.Search("")
		}
		return historyResult{picker: p, rows: rows, err: err}
	})
}

func (m *Model) finishHistory(msg historyResult) tea.Cmd {
	p := msg.picker
	if p != nil {
		if p != m.picker {
			return nil
		}
		m.finishWork(searchWork, msg.err != nil)
	}
	if msg.err != nil {
		if p != nil {
			m.picker = nil
		}
		m.statusbar.SetStatus("history failed · " + render.Cell(msg.err.Error()))
		if m.dialog == nil {
			m.notify("History unavailable", msg.err.Error())
		}
		return nil
	}
	if p == nil {
		return nil
	}
	p.loading = false
	p.source = make([]paletteEntry, 0, len(msg.rows))
	p.entries, p.labels = nil, nil
	for _, entry := range msg.rows {
		label := render.Cell(strings.Join(strings.Fields(entry.Query), " "))
		prefix := "  "
		if entry.Favorite {
			prefix = theme.Symbol("★ ", "* ")
		}
		p.source = append(p.source, paletteEntry{title: prefix + label, action: "restore", value: entry.Query})
		p.labels = append(p.labels, label)
	}
	p.row = max(0, min(p.row, len(m.matches())-1))
	return nil
}
