package tui

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/history"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/reporttemplate"
)

// Home sits above the invoking screen. Neither browsing a different client
// nor filtering changes the selected tab, connection index or editor focus.
type homeScreen struct {
	sections            []string
	section, row        int
	items, matches      []homeItem
	filter, empty, note string
	filtering           bool
	cancel              context.CancelFunc
	description         *dialog
	overview            *homeOverview
	parent              *homeScreen
	shortcut            string
}

type homeItem struct {
	client, title, detail string
	action, value         string
	production            bool
	tab                   int
	buffer                int
	object                db.TableInfo
	notice                *dialog
}

func (m *Model) showHome() {
	m.drag = noDivider
	sections := []string{"Profiles", "Favorites", "Queries", "Reports"}
	if m.cfg.History {
		sections = append(sections, "Recent")
	}
	if len(m.tabs) > 1 {
		sections = append(sections, "Tabs")
	}
	m.home = &homeScreen{sections: sections}
	m.home.profiles(m.cfg)
	m.home.search("")
}

func (h *homeScreen) profiles(cfg *config.Config) {
	h.overview = &homeOverview{stars: make(map[string]bool)}
	profiles := make(map[string]config.Connection)
	duplicate, assigned := map[string]bool{}, map[string]bool{}
	for _, c := range cfg.Connections {
		_, duplicate[c.Name] = profiles[c.Name]
		profiles[c.Name] = c
	}
	add := func(client, name string) {
		c, ok := profiles[name]
		item := homeItem{client: client, title: name, value: name, production: c.Production}
		switch {
		case config.ValidateConnectionName(name) != nil:
			item.title, item.detail = "Invalid profile", "invalid"
		case !ok:
			item.detail = "missing"
		case duplicate[name]:
			item.detail = "ambiguous"
		case c.Validate() != nil:
			item.detail = "invalid"
		default:
			item.action = "profile"
			switch {
			case c.SSH != nil:
				item.detail = "SSH"
			case c.Env != "":
				item.detail = "env"
			case c.HasSecretRef() || c.Keyring != "":
				item.detail = "protected"
			default:
				item.detail = c.Engine().Name
			}
		}
		h.items = append(h.items, item)
	}
	for _, client := range cfg.Clients {
		if client.Favorite {
			h.overview.stars[client.Name] = true
		}
		if len(client.Profiles) == 0 {
			h.items = append(h.items, homeItem{client: client.Name, detail: "no profiles"})
		}
		for _, name := range client.Profiles {
			add(client.Name, name)
			assigned[name] = true
		}
	}
	for _, c := range cfg.Connections {
		if !assigned[c.Name] {
			add("", c.Name)
			assigned[c.Name] = true
		}
	}
	if len(cfg.Connections) == 0 {
		h.items = append(h.items,
			homeItem{action: "demo", title: "Explore the demo", detail: "s"},
			homeItem{action: "connect", title: "Open Connections", detail: "c"})
	}
}

func (m *Model) homeSection(index int) tea.Cmd {
	sections := m.home.sections
	m.closeHome()
	h := &homeScreen{sections: sections, section: (index + len(sections)) % len(sections)}
	m.home = h
	switch name := sections[h.section]; name {
	case "Profiles":
		h.profiles(m.cfg)
	case "Tabs":
		for i, w := range m.tabs {
			label := w.profileName
			if label == "" || config.ValidateConnectionName(label) != nil {
				label = "Temporary target"
				if w.dsn == db.DemoDSN {
					label = "Demo"
				}
			}
			status := fmt.Sprintf("tab %d", i+1)
			if i == m.current {
				h.row = i
				status += " · active"
			}
			if m.pinned(w) {
				status += " · pinned"
			}
			h.items = append(h.items, homeItem{action: "tab", tab: i, client: w.clientName,
				title: label, production: w.production, detail: status})
		}
	case "Queries", "Reports":
		h.resources(m.cfg, name == "Reports")
		if name == "Queries" && m.pool != nil && (m.profileName != "" || m.dsn == db.DemoDSN) {
			h.items = append(h.items, homeItem{title: "Query bookmarks", action: "bookmarks", detail: "this profile"})
		}
	case "Favorites", "Recent":
		h.empty = "Open a profile or the demo"
		if m.pool != nil {
			return m.readHomeHistory(name == "Favorites")
		}
	}
	h.matches = h.items
	return nil
}

func (h *homeScreen) resources(cfg *config.Config, reports bool) {
	names := map[string]bool{}
	action := "snippet"
	h.empty = "No snippets in config.json"
	if reports {
		action, h.empty = "report", "No templates in reports/"
		files, err := reporttemplate.List()
		if err != nil {
			h.note = "Cannot list saved reports"
		}
		for _, name := range files {
			names[name] = true
		}
	} else {
		for name := range cfg.Snippets {
			names[name] = true
		}
	}
	assigned := map[string]bool{}
	for _, c := range cfg.Clients {
		refs := c.Queries
		if reports {
			refs = c.Reports
		}
		for _, ref := range refs {
			assigned[ref.Name] = true
			e := homeItem{action: action, client: c.Name, value: ref.Name, title: ref.DisplayName()}
			if !names[ref.Name] {
				e.action, e.detail = "", "missing"
			} else if e.title != ref.Name {
				e.detail = ref.Name
			}
			h.items = append(h.items, e)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(names)) {
		if !assigned[name] {
			h.items = append(h.items, homeItem{action: action, value: name, title: name})
		}
	}
}

type homeResult struct {
	screen            *homeScreen
	objects           []db.TableInfo
	sql               []history.Entry
	objectErr, sqlErr error
}

// Only consult the active tab's stores after the user enters a section.
// A section change retires the request even if the user comes straight back.
func (m *Model) readHomeHistory(favorites bool) tea.Cmd {
	h, objects, queries := m.home, m.favorites.store, m.queries
	enabled := m.cfg.History
	h.empty = "No SQL history yet"
	if favorites {
		h.empty = "Ctrl+S stars a table or view"
	}
	ctx, cancel := context.WithCancel(m.session)
	h.cancel = cancel
	return request(ctx, 5*time.Second, func(ctx context.Context) tea.Msg {
		r := homeResult{screen: h}
		if favorites && ctx.Err() == nil {
			r.objects, r.objectErr = objects.List()
		}
		if enabled && ctx.Err() == nil {
			r.sql, r.sqlErr = queries.Recent(ctx)
		}
		return r
	})
}

func (m *Model) finishHome(r homeResult) {
	h := m.home
	if h != r.screen || h.cancel == nil {
		return
	}
	h.cancel()
	h.cancel = nil
	for _, object := range r.objects {
		e := objectEntry(object)
		h.items = append(h.items, homeItem{action: "table", title: e.title, detail: e.detail, object: object})
	}
	for _, entry := range r.sql {
		if !entry.Favorite && h.sections[h.section] == "Favorites" {
			continue
		}
		title := render.Cell(strings.Join(strings.Fields(entry.Query), " "))
		detail := "SQL"
		if entry.Favorite {
			detail = "* SQL"
		}
		h.items = append(h.items, homeItem{action: "restore", title: title, detail: detail, value: entry.Query})
	}
	h.search(h.filter)
	if r.objectErr != nil || r.sqlErr != nil {
		h.note = "Local history unavailable"
	}
}

func (m *Model) closeHome() {
	if o := m.home.overview; o != nil && o.cancel != nil {
		o.cancel()
	}
	if m.home.cancel != nil {
		m.home.cancel()
	}
	m.home = nil
}

// A selection from Connections leaves that screen too. Esc, section changes
// and offline report descriptions keep its original list and filter intact.
func (m *Model) leaveHome() {
	m.closeHome()
	m.connmanager.SetActive(false)
}

func (m Model) homeTarget(e homeItem) bool {
	return m.pool != nil && (e.client == "" || e.client == m.clientName && !m.pinned(m.workspace))
}

func (m *Model) chooseHome(e homeItem) tea.Cmd {
	h := m.home
	switch e.action {
	case "review":
		for _, b := range m.buffers {
			if b.number == e.buffer && b.review != "" && m.pool != nil && m.dialog == nil {
				m.leaveHome()
				return m.selectBuffer(b)
			}
		}
		h.note = "Review unavailable"
	case "notice":
		h.description = e.notice
		h.description.offset = 0
	case "connect":
		m.closeHome()
		if !m.connmanager.Active() {
			return m.connections()
		}
	case "profile", "demo":
		var profile config.Connection
		if e.action == "profile" {
			i, err := m.cfg.Find(e.value)
			if err != nil || m.cfg.ClientForProfile(e.value) != e.client || m.cfg.Connections[i].Validate() != nil {
				h.note = "Profile unavailable"
				return nil
			}
			profile = m.cfg.Connections[i]
		}
		m.leaveHome()
		var cmd tea.Cmd
		if e.action == "profile" {
			cmd = m.openProfile(profile)
		} else {
			cmd = m.openConnection(db.DemoDSN, nil)
		}
		// The regular --demo launch runs an example. Home leaves it as a draft.
		if m.demoStartup {
			m.demoStartup = false
			m.focus(panelSidebar)
			m.snapLayout()
		}
		return cmd
	case "tab":
		m.leaveHome()
		m.activate(e.tab)
	case "report":
		if !m.homeTarget(e) {
			h.description = describeReport(e.client, e.value)
			if h.description == nil {
				h.note = "Cannot describe report"
			}
			return nil
		}
		m.leaveHome()
		return m.openReport(e.value)
	case "snippet", "restore":
		if !m.homeTarget(e) {
			h.note = "Open a matching profile"
			return nil
		}
		sql := e.value
		if e.action == "snippet" {
			sql = m.cfg.Snippets[e.value]
		}
		b := m.addBuffer(sql)
		if b == nil {
			h.note = "Cannot open exact SQL text"
			return nil
		}
		m.leaveHome()
		return m.selectBuffer(b)
	case "bookmarks":
		m.leaveHome()
		return m.openBookmarks()
	case "table":
		if m.favorites.saving {
			h.note = "Saving favorites. Try again"
			return nil
		}
		m.leaveHome()
		m.picker = &switcher{title: "Favorites", favorites: true}
		m.picker.add(objectEntry(e.object))
		return m.checkFavorite(e.object)
	default:
		h.note = "Check config.json"
	}
	return nil
}
