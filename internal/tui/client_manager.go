package tui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/rivo/uniseg"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/render"
)

type clientStage int

const (
	clientActions clientStage = iota
	clientProfiles
	clientNames
	clientNameInput
	clientReview
)

// Keep each filtered list and its cursor while drilling down. The entire
// stack sits above the invoking screen, independent of per-tab requests.
type clientManager struct {
	back           *clientManager
	stage          clientStage
	change         clientChange
	list           switcher
	empty, problem string
}

func (m *Model) manageClients() {
	p := &clientManager{}
	p.list.title = "Manage clients"
	for _, action := range []string{createClient, renameClient, moveProfile, changeGuard} {
		p.list.add(paletteEntry{title: action, action: action})
	}
	m.clients, m.drag = p, noDivider
}

func ownerLabel(name string) string {
	if name == "" {
		return "Ungrouped"
	}
	return render.Cell(name)
}

func (p *clientManager) profiles(cfg *config.Config, selected string) {
	p.stage, p.list.title = clientProfiles, "Choose profile"
	p.empty = "Add a saved profile first"
	owners := make(map[string]string)
	counts := make(map[string]int)
	for _, g := range cfg.Clients {
		for _, name := range g.Profiles {
			owners[name] = g.Name
		}
	}
	for _, c := range cfg.Connections {
		counts[c.Name]++
	}
	for _, c := range cfg.Connections {
		e := paletteEntry{title: render.Cell(c.Name), value: c.Name, detail: ownerLabel(owners[c.Name])}
		switch {
		case config.ValidateConnectionName(c.Name) != nil:
			e.title, e.action = "Invalid name", "blocked"
		case counts[c.Name] > 1:
			e.title, e.action = "Ambiguous "+e.title, "blocked"
		case c.Validate() != nil:
			e.title, e.action = "Invalid "+e.title, "blocked"
		case c.Production:
			e.title = "PROD " + e.title
		}
		if selected == c.Name {
			p.list.row = len(p.list.source)
		}
		p.list.add(e)
	}
	for _, g := range cfg.Clients {
		for _, name := range g.Profiles {
			if counts[name] == 0 {
				p.list.add(paletteEntry{title: "Missing " + render.Cell(name), detail: render.Cell(g.Name), action: "blocked"})
			}
		}
	}
}

func (p *clientManager) names(cfg *config.Config, selected string) {
	p.stage, p.list.title = clientNames, "Choose client"
	p.empty = "Create a client first"
	if p.change.action == moveProfile {
		p.list.title = "Move to client"
		if p.change.from != "" {
			p.empty = "No other client available"
		}
	}
	for _, g := range cfg.Clients {
		if g.Name == p.change.from {
			continue
		}
		if g.Name == selected {
			p.list.row = len(p.list.source)
		}
		detail := fmt.Sprintf("%d profiles", len(g.Profiles))
		if len(g.Profiles) == 1 {
			detail = "1 profile"
		}
		p.list.add(paletteEntry{title: render.Cell(g.Name), value: g.Name, detail: detail})
	}
}

func (m *Model) chooseClientAction() {
	p := m.clients
	next := &clientManager{back: p, change: p.change}
	change := &next.change
	var entry paletteEntry
	if p.stage != clientNameInput {
		entries := p.list.filtered()
		if p.list.row >= len(entries) {
			return
		}
		entry = entries[p.list.row]
		if entry.action == "blocked" {
			p.problem = "Check config.json"
			return
		}
	}
	switch p.stage {
	case clientActions:
		if m.cfg.ValidateClients() != nil {
			p.problem = "Check client ownership"
			return
		}
		change.action = entry.action
		if change.action == renameClient {
			next.names(m.cfg, m.browsedClient())
		} else {
			next.profiles(m.cfg, m.browsedProfile())
		}
	case clientProfiles:
		i, err := m.cfg.Find(entry.value)
		if err != nil {
			p.problem = "Check profile reference"
			return
		}
		change.profile, change.from = entry.value, m.cfg.ClientForProfile(entry.value)
		change.production = m.cfg.Connections[i].Production
		switch change.action {
		case changeGuard:
			next.stage = clientReview
		case createClient:
			next.stage = clientNameInput
		case moveProfile:
			next.names(m.cfg, m.browsedClient())
		}
	case clientNames:
		if change.action == renameClient {
			change.from = entry.value
			next.stage = clientNameInput
		} else {
			change.to = entry.value
			next.stage = clientReview
		}
	case clientNameInput:
		change.to = p.list.filter
		next.stage = clientReview
	}
	if next.stage == clientReview {
		if _, err := change.proposed(m.cfg); err != nil {
			p.problem = err.Error()
			return
		}
	}
	m.clients = next
}

func (m Model) browsedProfile() string {
	if m.connmanager.Active() {
		return m.connmanager.SelectedProfile()
	}
	if p := m.picker; p != nil && p.clientBrowser {
		if rows := p.filtered(); p.row < len(rows) && rows[p.row].action == "client-open" {
			return rows[p.row].value
		}
	}
	return m.profileName
}

func (m Model) browsedClient() string {
	if p := m.picker; p != nil && p.clientBrowser {
		if p.client != "" {
			return p.client
		}
		if rows := p.filtered(); p.row < len(rows) {
			return rows[p.row].value
		}
	}
	return m.clientName
}

func (m *Model) saveClientChange() {
	c := m.clients.change
	if err := c.save(m.cfg); err != nil {
		m.clients.problem = err.Error()
		return
	}
	if c.action == changeGuard && !c.production {
		m.protectProfile(c.profile)
	}
	for _, w := range m.tabs {
		w.invalidateCommands()
	}
	if m.connmanager.Active() {
		m.connmanager.RefreshClients()
	}
	if p := m.picker; p != nil && p.clientBrowser {
		name := c.to
		if name == "" {
			name = c.from
		}
		m.showClients(name)
		if p.client != "" && name != "" {
			m.showClient(name)
		}
	}
	m.manageClients()
	m.clients.list.note = "Saved. No connection opened"
}

func (m *Model) clientInput(msg tea.Msg) tea.Cmd {
	p := m.clients
	key, text := "", ""
	switch v := msg.(type) {
	case tea.KeyPressMsg:
		key, text = v.String(), v.Text
	case tea.PasteMsg:
		text = v.Content
	case tea.MouseWheelMsg:
		if v.Button == tea.MouseWheelUp {
			key = "up"
		} else {
			key = "down"
		}
	default:
		return nil
	}
	list := &p.list
	switch {
	case key == "ctrl+c":
		return tea.Quit
	case key == "esc" || key == "backspace" && list.filter == "" && p.back != nil:
		m.clients = p.back
		return nil
	case p.stage == clientReview && key == "ctrl+y":
		m.saveClientChange()
		return nil
	case key == "enter" && p.stage != clientReview:
		m.chooseClientAction()
		return nil
	}
	_, rows := m.clientSize()
	limit := len(list.filtered()) - 1
	if p.stage == clientReview {
		limit = len(m.clientReviewLines()) - rows
	}
	limit = max(0, limit)
	list.row = min(list.row, limit)
	switch key {
	case "up":
		list.row--
	case "down":
		list.row++
	case "pgup":
		list.row -= rows
	case "pgdown":
		list.row += rows
	case "home":
		list.row = 0
	case "end":
		list.row = limit
	default:
		if p.stage == clientReview {
			return nil
		}
		switch key {
		case "ctrl+u":
			list.filter = ""
		case "backspace":
			last := 0
			for g := uniseg.NewGraphemes(list.filter); g.Next(); {
				last, _ = g.Positions()
			}
			list.filter = list.filter[:last]
		default:
			if text == "" {
				return nil
			}
			if strings.ContainsAny(text, "\n\r\t\x1b") || connectionText.MatchString(list.filter+text) {
				p.problem = "Use a public name only"
				return nil
			}
			list.filter += text
		}
		list.row = 0
	}
	if p.stage != clientReview {
		p.problem, list.note = "", ""
	}
	list.row = max(0, min(list.row, limit))
	return nil
}
