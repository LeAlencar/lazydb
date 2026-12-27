package tui

import (
	"context"
	"encoding/hex"
	"path/filepath"
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/tui/components/tableview"
)

// Resolve names against the current config. Never fall back to a remembered
// index, which may now refer to an entirely different connection.
func (m Model) savedProfile(name string) (config.Connection, bool) {
	i, err := m.cfg.Find(name)
	if err != nil || !sessionName(name) {
		return config.Connection{}, false
	}
	profile := m.cfg.Connections[i]
	return profile, profile.Validate() == nil
}

// Review the names before looking up keyring entries or starting any I/O
// against databases, including background tabs.
func (m *Model) offerSession() {
	m.connmanager.SetActive(true)
	path, err := config.Path()
	if err != nil {
		m.connmanager.SetError("Session directory unavailable")
		return
	}
	m.sessionPath = filepath.Join(filepath.Dir(path), "session.json")
	s, err := readSession(m.sessionPath, time.Now())
	if err != nil {
		m.connmanager.SetError("Cannot read private session.json")
		m.sessionPath = ""
		return
	}
	if s == nil {
		return
	}
	// Prune removed profiles and revoked text permissions even if the user
	// skips this restore. Rewriting must not extend the snapshot's lifetime.
	kept := savedSession{Version: s.Version, SavedAt: s.SavedAt}
	pruned := false
	var lines []string
	for i, tab := range s.Tabs {
		c, ok := m.savedProfile(tab.Profile)
		_, targetErr := hex.DecodeString(tab.Target)
		if !ok || len(tab.Target) != 64 || targetErr != nil {
			continue
		}
		if tab.Draft != "" && (!m.cfg.Session.Drafts || len(tab.Draft) > maxDraftBytes || !sessionText(tab.Draft, "")) {
			tab.Draft, pruned = "", true
		}
		label := render.Cell(c.Name)
		if owner := m.cfg.ClientForProfile(c.Name); owner != "" {
			label = render.Cell(owner) + " / " + label
		}
		if c.Production {
			label = "PROD  " + label
		}
		if t := tab.Table; t != nil && sessionName(t.Schema) && sessionName(t.Name) {
			for j := range t.Filters {
				t.Filters[j].UserInput = true
			}
			count := len(t.Filters)
			t.sanitize(m.cfg.Session.FilterValues, "")
			pruned = pruned || len(t.Filters) != count
			label += " / " + render.Cell(t.Schema+"."+t.Name)
		} else if t != nil {
			tab.Table, pruned = nil, true
		}
		if i == s.Current {
			kept.Current = len(kept.Tabs)
		}
		kept.Tabs = append(kept.Tabs, tab)
		lines = append(lines, label)
	}
	if pruned || len(kept.Tabs) != len(s.Tabs) {
		if err := writeSession(m.sessionPath, kept); err != nil {
			m.connmanager.SetError("Cannot prune private session.json")
			m.sessionPath = ""
			return
		}
	}
	if len(lines) == 0 {
		m.connmanager.SetError("No saved session profiles available")
		return
	}
	if len(lines) < len(s.Tabs) {
		lines = append(lines, "Removed unavailable profiles.")
	}
	lines = append(lines, "", "Reconnect and reload tables? Drafts will not run.")
	m.connmanager.SetActive(false)
	m.dialog = &dialog{mode: restoreDialog, title: "Restore session?", lines: lines, session: &kept}
}

func (m *Model) resumeSession(s *savedSession) tea.Cmd {
	var cmds []tea.Cmd
	active := 0
	targets := make(map[string]string)
	for i, tab := range s.Tabs {
		c, ok := m.savedProfile(tab.Profile)
		if !ok {
			continue
		}
		var cmd tea.Cmd
		if c.SecretRef != "" {
			// Check the fingerprint in the connection command before
			// opening a pool or applying saved SQL and table state.
			cmd = m.openTarget("", c.SSH, &c, &tab)
		} else {
			dsn, resolved := targets[c.Name]
			if !resolved {
				dsn, _ = c.ResolveDSN()
				targets[c.Name] = dsn
			}
			if tab.Target == "" || sessionTarget(clientProfileKey(m.cfg.ClientForProfile(c.Name), c.Name), dsn, c.SSH) != tab.Target {
				continue
			}
			cmd = m.openTarget(dsn, c.SSH, &c, nil)
			m.resumeTab(tab)
		}
		cmds = append(cmds, bind(m.workspace, cmd))
		if i == s.Current {
			active = m.current
		}
	}
	if len(cmds) == 0 {
		m.connmanager.SetActive(true)
		m.connmanager.SetError("Saved profiles changed or unavailable")
		return m.connmanager.Init()
	}
	m.activate(active)
	if len(cmds) != len(s.Tabs) {
		m.notify("Session", "Skipped changed or unavailable profiles.")
	}
	return tea.Batch(cmds...)
}

func (m *Model) resumeTab(tab savedTab) {
	if tab.Draft != "" {
		m.queryeditor.SetQuery(tab.Draft)
	}
	m.customWidth, m.customHeight = max(0, tab.Width), max(0, tab.Height)
	m.hideExplorer, m.fullQuery, m.showQuery = tab.HideExplorer, tab.FullQuery, tab.ShowQuery
	if tab.Panel < panelSidebar || tab.Panel > panelQuery || tab.Panel == panelQuery && !m.showQuery {
		tab.Panel = panelSidebar
	}
	m.focus(tab.Panel)
	m.zoomed = tab.Zoomed && tab.Panel != panelQuery
	m.snapLayout()

	m.restoreTable = tab.Table
}

type checkedTable struct {
	table *savedTable
	view  tableview.Bookmark
	err   error
}

func (m *Model) skipTable(reason string) {
	m.restoreTable = nil
	m.statusbar.SetStatus(reason)
	if m.activePanel != panelQuery {
		m.focus(panelSidebar)
		m.snapLayout()
	}
}

func (m *Model) resumeTable() tea.Cmd {
	t := m.restoreTable
	m.sidebar.SelectTable(t.Schema, t.Name)
	selected, ok := m.sidebar.SelectedTable()
	if !ok || selected.Schema != t.Schema || selected.Table != t.Name {
		m.skipTable("Saved table unavailable")
		return nil
	}
	if t.SelectOnly {
		m.skipTable("Filters omitted · select table to open")
		return nil
	}
	// Check the live catalog before starting even the parallel row count.
	view := tableview.Bookmark{Pin: t.Pin, Query: db.TableQuery{Sort: t.Sort, Desc: t.Desc, Filters: t.Filters}}
	if !view.Query.Active() && t.Pin == "" {
		return m.openCheckedTable(checkedTable{table: t, view: view})
	}
	pool := m.pool
	return request(m.catalogCtx, 30*time.Second, func(ctx context.Context) tea.Msg {
		cols, err := pool.DescribeTable(ctx, t.Schema, t.Name)
		if err == nil {
			_, _, err = view.Query.Preview(pool, t.Schema, t.Name, cols)
			if !slices.ContainsFunc(cols, func(c db.ColumnInfo) bool { return c.Name == t.Pin }) {
				view.Pin = ""
			}
		}
		return checkedTable{t, view, err}
	})
}

func (m *Model) openCheckedTable(msg checkedTable) tea.Cmd {
	if m.restoreTable != msg.table {
		return nil // navigation superseded the catalog request
	}
	if msg.err != nil {
		m.skipTable("Saved table or columns unavailable")
		return nil
	}
	t := msg.table
	msg.view.LoadLayout, msg.view.SessionPin = true, true
	cmd := m.loadView(t.Schema, t.Name, msg.view, true)
	m.tableview.SelectTab(t.Tab)
	return cmd
}
