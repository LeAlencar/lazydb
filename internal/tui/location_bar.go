package tui

import (
	"fmt"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/theme"
	"github.com/lealencar/lazydb/internal/tui/components/tableview"
)

// A temporary connection has no public database or host label.
func (w *workspace) locationProfile() string {
	if config.ValidateConnectionName(w.profileName) == nil {
		return render.Cell(w.profileName)
	}
	if w.dsn == db.DemoDSN {
		return "demo"
	}
	return "Temporary"
}

func (w *workspace) locationClient() string {
	if config.ValidateConnectionName(w.clientName) != nil {
		return ""
	}
	return render.Cell(w.clientName)
}

func (w *workspace) locationScope(room int) string {
	profile := w.locationProfile()
	if client := w.locationClient(); client != "" {
		return clientIdentity(client, profile, room)
	}
	return ansi.Truncate(profile, room, "…")
}

func (w *workspace) breadcrumbs(room int) string {
	scope := w.locationScope(room)
	name := render.Cell(w.tableview.TableName())
	if name == "" || room < 6 {
		return scope
	}
	current := render.Cell(w.tableview.Schema()) + "." + name
	if g, _ := w.tableview.Record(); g.Detail() && w.tableview.DataActive() {
		current += " / Record"
	}
	// Keep both ends. Drop older hops first, then the schema and spacing.
	if ansi.StringWidth(scope)+3+ansi.StringWidth(current) > room {
		if packed := scope + "/" + current; ansi.StringWidth(packed) <= room {
			return packed
		}
		identity := w.locationScope(min(room-4, max(room/2, room-1-ansi.StringWidth(name))))
		return identity + "/" + ansi.Truncate(name, room-1-ansi.StringWidth(identity), "…")
	}
	sep := theme.Symbol(" › ", " > ")
	trail := current
	for i := len(w.back) - 1; i >= 0; i-- {
		hop := render.Cell(w.back[i].target.Table)
		if ansi.StringWidth(scope)+3+ansi.StringWidth(hop+sep+trail) > room {
			break
		}
		trail = hop + sep + trail
	}
	return scope + " / " + trail
}

func (m *Model) showLocation() {
	title := "Location"
	if m.production {
		title = "PROD · " + title
	}
	p := &switcher{title: title}
	if client := m.locationClient(); client != "" {
		p.add(paletteEntry{title: "Client  " + client, action: "location-client", detail: "Clients"})
	}
	p.add(paletteEntry{title: "Profile  " + m.locationProfile(), action: "location-profile", detail: "Home"})
	t := m.currentTable()
	if t.Schema != "" {
		p.add(paletteEntry{title: "Schema  " + render.Cell(t.Schema), action: "location-schema", table: t, detail: "Explorer"})
	}
	if t.Table != "" {
		p.add(paletteEntry{title: "Table  " + render.Cell(t.Table), action: "location-table", table: t, detail: "Data"})
		if g, _ := m.tableview.Record(); g.Data != nil && len(g.Data.Rows) > 0 {
			p.add(paletteEntry{title: "Record", action: "location-record", table: t, detail: "selected row"})
		}
	}
	for i := len(m.back) - 1; i >= 0; i-- {
		dest := m.back[i]
		p.add(paletteEntry{title: "Previous  " + render.Cell(dest.target.Schema+"."+dest.target.Table),
			detail: fmt.Sprintf("page %d · row %d", dest.view.Page+1, dest.view.Row+1), action: "location-visit", tab: i, table: dest.target})
	}
	m.picker = p
}

// A focus jump leaves the grid and SQL buffers in place. Keep just the
// presentation state needed for Back until the next ordinary panel/page change.
type locationFocus struct {
	panel                        panel
	tab                          int
	detail, zoomed, hideExplorer bool
}

func (m Model) currentFocus() locationFocus {
	g, _ := m.tableview.Record()
	return locationFocus{m.activePanel, m.tableview.ActiveTab(), g.Detail(), m.zoomed, m.hideExplorer}
}

func (m *Model) setLocationFocus(f locationFocus) {
	m.focus(f.panel)
	m.zoomed, m.hideExplorer = f.zoomed, f.hideExplorer
	m.tableview.SelectTab(tableview.TabData)
	if g := m.tableview.ColumnGrid(); g != nil && g.Detail() != f.detail {
		g.Key("enter", 0, 0)
	}
	m.tableview.SelectTab(f.tab)
}

func (m *Model) chooseLocation(e paletteEntry) tea.Cmd {
	switch e.action {
	case "location-client":
		m.showClients(m.clientName)
		return nil
	case "location-profile":
		m.showHome()
		for i, item := range m.home.matches {
			if item.action == "profile" && item.client == m.clientName && item.value == m.profileName {
				m.home.row = i
				break
			}
		}
		return nil
	case "location-visit":
		if e.tab < len(m.back) && m.back[e.tab].target == e.table {
			return m.navigate(m.back[e.tab], revisitRecord)
		}
		return nil
	}
	if e.table != m.currentTable() {
		return nil
	}
	from := m.currentFocus()
	to := from
	switch e.action {
	case "location-schema":
		m.sidebar.StopFilter()
		m.sidebar.SelectTable(e.table.Schema, "") // schema heading
		to.panel, to.zoomed, to.hideExplorer = panelSidebar, false, false
	case "location-table", "location-record":
		to.panel, to.tab, to.detail, to.zoomed = panelMain, tableview.TabData, e.action == "location-record", false
	}
	if to != from {
		m.setLocationFocus(to)
		m.locationBack = &from
	}
	return m.transition()
}
