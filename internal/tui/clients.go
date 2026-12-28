package tui

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/lealencar/lazydb/internal/clients"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/reporttemplate"
)

// Keep the legacy identity for ungrouped profiles. A client rename or
// reassignment must not silently move private drafts or history to a new owner.
func clientProfileKey(client, profile string) string {
	if client == "" {
		return profile
	}
	return client + "\x00" + profile
}

func (w *workspace) targetKey() string {
	name := clientProfileKey(w.clientName, w.profileName)
	if w.dsn == db.DemoDSN {
		return "demo:" + name
	}
	if w.secretProfile != nil {
		return sessionTarget(name, w.secretID, w.ssh)
	}
	return sessionTarget(name, w.dsn, w.ssh)
}

func (w *workspace) clientLabel() string {
	return render.Cell(w.clientName + " / " + w.profileName)
}

func (w *workspace) clientBreadcrumb(room int) string {
	label := w.clientIdentity(room)
	if table := w.tableview.TableName(); table != "" && ansi.StringWidth(label)+5 <= room {
		label += " · " + render.Cell(w.tableview.Schema()+"."+table)
	}
	return ansi.Truncate(label, room, "…")
}

func (w *workspace) clientIdentity(room int) string {
	return clientIdentity(w.clientName, w.profileName, room)
}

func clientIdentity(client, profile string, room int) string {
	client, profile = render.Cell(client), render.Cell(profile)
	label := client + " / " + profile
	if room < 3 || ansi.StringWidth(label) <= room {
		return ansi.Truncate(label, room, "…")
	}
	// In a narrow tab truncate the two sides independently so a long client
	// cannot hide the entire target name.
	available := room - 1
	left := min(ansi.StringWidth(client), max(available/2, available-ansi.StringWidth(profile)))
	return ansi.Truncate(client, left, "…") + "/" + ansi.Truncate(profile, available-left, "…")
}

// The general palette keeps unassigned snippets. A named client query is
// offered only on that client's tabs, under its local label.
func (m Model) appendSnippets(entries []paletteEntry) []paletteEntry {
	grouped := map[string]bool{}
	pinned := m.pinned(m.workspace)
	for _, client := range m.cfg.Clients {
		for _, query := range client.Queries {
			grouped[query.Name] = true
			if client.Name == m.clientName && !pinned {
				if sql, ok := m.cfg.Snippets[query.Name]; ok {
					entries = append(entries, paletteEntry{title: "Query  " + query.DisplayName(), detail: client.Name, action: "snippet", value: sql})
				}
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(m.cfg.Snippets)) {
		if !grouped[name] {
			entries = append(entries, paletteEntry{title: "Snippet  " + name, action: "snippet", value: m.cfg.Snippets[name]})
		}
	}
	return entries
}

func (m *Model) showClients(selected string) {
	p := &switcher{title: "Client workspaces", clientBrowser: true}
	if len(m.cfg.Clients) == 0 {
		p.add(paletteEntry{title: "Manage clients", action: "client-manage"})
	}
	for i, client := range m.cfg.Clients {
		detail := "browse"
		if client.Name == m.clientName && !m.pinned(m.workspace) {
			detail = "active"
		} else if len(client.Profiles) == 0 {
			detail = "no profiles"
		}
		if client.Name == selected {
			p.row = i
		}
		p.add(paletteEntry{title: render.Cell(client.Name), action: "client-browse", value: client.Name, detail: detail})
	}
	m.picker = p
}

// Browsing another client only replaces the picker. The active workspace,
// editor and connection stay put until an explicit tab or profile choice.
func (m *Model) showClient(name string) {
	groups, err := clients.List(m.cfg, name)
	if err != nil {
		m.picker.note = err.Error()
		return
	}
	group := groups[0]
	// A nil source would populate an empty workspace with palette commands.
	p := &switcher{title: "Browse · " + render.Cell(name), client: name, clientBrowser: true, source: []paletteEntry{}}
	for i, w := range m.tabs {
		if w.clientName == name {
			p.add(paletteEntry{title: fmt.Sprintf("Tab %d  %s", i+1, render.Cell(w.profileName)), detail: "switch", action: "tab", tab: i})
		}
	}
	add := func(entry paletteEntry, status string) {
		if status != "ok" {
			entry.action, entry.detail = "client-blocked", ""
			entry.title = status + " · " + entry.title
		}
		p.add(entry)
	}
	for _, profile := range group.Profiles {
		title := "Open " + render.Cell(profile.Name)
		if len(profile.Aliases) > 0 {
			title += " · " + render.Cell(strings.Join(profile.Aliases, ", "))
		}
		if profile.Production {
			title = "PROD " + title
		}
		add(paletteEntry{title: title, detail: "new tab", action: "client-open", value: profile.Name}, profile.Status)
	}
	for _, query := range group.Queries {
		detail := "insert"
		if name != m.clientName || m.pinned(m.workspace) {
			detail = "select profile first"
		}
		add(paletteEntry{title: "Query  " + render.Cell(query.DisplayName()), detail: detail, action: "client-query", value: query.Name}, query.Status)
	}
	for _, rpt := range group.Reports {
		add(paletteEntry{title: "Report  " + render.Cell(rpt.DisplayName()), detail: "describe", action: "client-report", value: rpt.Name}, rpt.Status)
	}
	m.picker = p
}

func (m *Model) chooseClientEntry(e paletteEntry) tea.Cmd {
	p := m.picker
	switch e.action {
	case "client-manage":
		m.manageClients()
	case "client-list":
		m.showClients(m.clientName)
	case "client-browse":
		m.showClient(e.value)
	case "client-blocked":
		p.note = "Check client references in config.json"
	case "client-open":
		index, err := m.cfg.Find(e.value)
		if err != nil || m.cfg.ClientForProfile(e.value) != p.client || m.cfg.Connections[index].Validate() != nil {
			p.note = "Profile unavailable · check config.json"
			return nil
		}
		m.closePicker()
		return m.openProfile(m.cfg.Connections[index])
	case "client-query":
		if p.client != m.clientName || m.pinned(m.workspace) {
			p.note = "Select a client tab or profile first"
			return nil
		}
		sql, ok := m.cfg.Snippets[e.value]
		if !ok {
			p.note = "Snippet unavailable"
			return nil
		}
		return m.chooseEntry(paletteEntry{action: "snippet", value: sql})
	case "client-report":
		description := describeReport(p.client, e.value)
		if description == nil {
			p.note = "Cannot describe report · check definition"
			return nil
		}
		m.closePicker()
		m.dialog = description
	}
	return nil
}

func describeReport(client, name string) *dialog {
	t, err := reporttemplate.Load(name)
	if err != nil {
		return nil
	}
	label := t.Name
	if client != "" {
		label = client + " / " + label
	}
	lines := []string{render.Cell(label), "", "Required parameters"}
	if len(t.Parameters) == 0 {
		lines = append(lines, "None")
	}
	for _, param := range t.Parameters {
		lines = append(lines, param.Name+" · "+param.Type)
	}
	lines = append(lines, "", "lazydb report describe "+t.Name+" --json")
	return &dialog{title: "Saved report · offline", lines: lines}
}
