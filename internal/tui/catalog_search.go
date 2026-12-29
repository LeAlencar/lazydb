package tui

import (
	"context"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/lealencar/lazydb/internal/objectsearch"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/tui/components/sidebar"
	"github.com/lealencar/lazydb/internal/tui/components/tableview"
)

func (m *Model) filterPicker(term string) tea.Cmd {
	if m.picker.commands() {
		switch {
		case strings.HasPrefix(term, "*"):
			return m.openFavorites(term[1:])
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
	if m.picker.favorites && m.picker.cancel != nil {
		// Editing the search supersedes a pending open of the old selection.
		return m.openFavorites(term)
	}
	m.picker.filter, m.picker.row = term, 0
	if m.picker.commands() && term == "" {
		m.picker.row = m.current
	}
	return nil
}

// Each changed term invalidates both the timer and any ongoing metadata reads.
// Searching commands or scrolling never issues database queries.
func (m *Model) openCatalog(term string) tea.Cmd {
	m.closePicker()
	p := &switcher{title: "Search catalog", catalog: true, filter: term}
	m.picker = p
	if m.pool == nil {
		p.note = "Not connected · esc close"
		return nil
	}
	if strings.TrimSpace(term) == "" {
		p.note = "Type a name to load metadata · esc close"
		return nil
	}
	catalog := m.metadata()
	owner, cancel := context.WithCancel(m.catalogCtx)
	p.cancel, p.loading = cancel, true
	m.beginWork(searchWork)
	return request(owner, 15*time.Second, func(ctx context.Context) tea.Msg {
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(200 * time.Millisecond):
		}
		result, err := objectsearch.Find(ctx, catalog, "", term, 100)
		msg := pickerResult{target: p}
		if err != nil {
			msg.failed = true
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
				table: sidebar.TableSelectedMsg{Schema: match.Schema, Table: match.Table}, isView: match.Kind == "view"})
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
