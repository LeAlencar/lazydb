package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/tui/components/sidebar"
)

func clientFixture(t *testing.T) *config.Config {
	t.Helper()
	cfg, _ := sessionFixture(t) // Two named profiles for the same isolated SQLite file.
	cfg.Session = config.Session{}
	cfg.History = true
	cfg.Connections[0].Production = true
	cfg.Snippets = map[string]string{"north-query": "SELECT 11", "south-query": "SELECT 22", "common": "SELECT 33"}
	cfg.Clients = []config.Client{
		{Name: "North", Profiles: []string{"warehouse"}, Queries: []config.ClientResource{{Name: "north-query", Label: "Orders"}}, Reports: []config.ClientResource{{Name: "north-sales", Label: "Sales"}}},
		{Name: "South", Profiles: []string{"local"}, Queries: []config.ClientResource{{Name: "south-query", Label: "Orders"}}, Reports: []config.ClientResource{{Name: "south-sales", Label: "Sales"}}},
	}
	path, err := config.Path()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(filepath.Dir(path), "reports")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"north", "south"} {
		if err := os.WriteFile(filepath.Join(dir, name+"-sales.sql"), []byte("SELECT {{"+name+":int}}, 'template-literal'"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return cfg
}

func TestClientSelectionAndDraftIsolation(t *testing.T) {
	cfg := clientFixture(t)
	m, drive := configuredApp(t, cfg, "")
	enter, esc := tea.KeyPressMsg{Code: tea.KeyEnter}, tea.KeyPressMsg{Code: tea.KeyEscape}
	if !m.connmanager.Active() || m.dsn != "" || m.pool != nil {
		t.Fatal("remembered index opened a grouped profile")
	}
	view := checkFrame(t, m, 80, 24)
	if !strings.Contains(view, "PROD  North / warehouse") || !strings.Contains(view, "South / local") {
		t.Fatal(view)
	}
	selection := step(m, enter)
	drive(step(m, selection()))
	if m.clientName != "North" || !m.production || m.pool == nil {
		t.Fatal("lost profile ownership or production flag")
	}
	drive(step(m, sidebar.TableSelectedMsg{Schema: "main", Table: "Inventory"}))
	typeText(m, "l:")
	m.queryeditor.SetQuery("-- north\n")
	first := m.workspace
	bookmark := first.tableview.Bookmark()
	if err := first.queries.Add("SELECT 'north only'"); err != nil {
		t.Fatal(err)
	}
	// The picker is a preview, even for a client with only one target.
	step(m, controlKey('k'))
	typeText(m, "clients")
	step(m, enter)
	if m.picker == nil || m.picker.title != "Client workspaces" {
		t.Fatal("client workspaces missing from the command palette")
	}
	typeText(m, "South")
	if cmd := step(m, enter); cmd != nil || m.workspace != first || m.picker == nil || m.picker.client != "South" || len(m.tabs) != 1 {
		t.Fatal("client choice connected or switched the active tab")
	}
	view = checkFrame(t, m, 32, 12)
	if !strings.Contains(view, "Browse · South") || !strings.Contains(view, "Open local") || !strings.Contains(view, "PROD") {
		t.Fatal(view)
	}
	typeText(m, "Orders")
	if cmd := step(m, enter); cmd != nil || m.picker == nil || m.queryeditor.SQL() != "-- north\n" || m.workspace != first {
		t.Fatal("cross-client query modified the active draft")
	}
	step(m, controlKey('u'))
	step(m, tea.KeyPressMsg{Code: tea.KeyBackspace})
	if m.picker == nil || m.picker.row != 1 || m.picker.client != "" {
		t.Fatal("returning to the directory lost the browsed client")
	}
	step(m, enter)
	typeText(m, "Sales")
	step(m, enter)
	view = checkFrame(t, m, 80, 24)
	if m.dialog == nil || !strings.Contains(view, "South / south-sales") || !strings.Contains(view, "south · int") ||
		strings.Contains(view, "template-literal") || m.workspace != first || m.queryeditor.Results() != nil {
		t.Fatal("report description exposed SQL, ran a query or switched clients", view)
	}
	step(m, esc)
	browse := func(name string) {
		t.Helper()
		step(m, controlKey('b'))
		typeText(m, "s"+name)
		step(m, enter)
		if m.picker == nil || m.picker.client != name {
			t.Fatalf("cannot browse %s", name)
		}
	}
	browse("South")
	typeText(m, "Open local")
	drive(step(m, enter))
	if m.clientName != "South" || m.profileName != "local" || m.pool == nil || m.pool == first.pool ||
		m.queryeditor.SQL() != "" || m.queryeditor.Results() != nil || m.tableview.TableName() != "" || len(m.tabs) != 2 {
		t.Fatal("explicit open reused another client's state")
	}
	if rows, err := m.queries.Search(""); err != nil || len(rows) != 0 {
		t.Fatal("same-DSN history crossed client boundaries", rows, err)
	}
	second := m.workspace
	browse("South")
	typeText(m, "Orders")
	drive(step(m, enter))
	if m.activePanel != panelQuery || m.queryeditor.SQL() != "SELECT 22" || m.cancelQuery != nil || m.queryeditor.Results() != nil {
		t.Fatal("query choice should only fill the South editor")
	}
	browse("North")
	typeText(m, "Tab 1")
	if cmd := step(m, enter); cmd != nil || m.workspace != first || m.activePanel != panelQuery ||
		m.tableview.Bookmark().Column != bookmark.Column || m.queryeditor.SQL() != "-- north\n" || second.queryeditor.SQL() != "SELECT 22" {
		t.Fatal("switch did not restore the original tab, selection, focus and draft")
	}
	step(m, controlKey('k'))
	typeText(m, "Orders")
	// Tabs can also fuzzy-match "Orders". Only North's snippet belongs here.
	matches := m.matches()
	if len(matches) == 0 || matches[0].action != "snippet" || matches[0].value != "SELECT 11" {
		t.Fatal("North's query is missing", matches)
	}
	for _, entry := range matches[1:] {
		if entry.action == "snippet" {
			t.Fatal("active palette included another client's query", matches)
		}
	}
	drive(step(m, enter))
	if m.queryeditor.SQL() != "-- north\nSELECT 11" || m.queryeditor.Results() != nil || m.cancelQuery != nil {
		t.Fatal("snippet ran or replaced the existing draft", m.queryeditor.SQL())
	}
	drive(step(m, tea.KeyPressMsg{Code: tea.KeyF5}))
	if m.dialog == nil || m.dialog.mode != runDialog || m.dialog.sql != "-- north\nSELECT 11" || m.cancelQuery != nil {
		t.Fatal("client query bypassed the production confirmation")
	}
	for _, size := range [][2]int{{32, 12}, {80, 24}} {
		view = checkFrame(t, m, size[0], size[1])
		if !strings.Contains(view, "PROD") || !strings.Contains(view, "North / warehouse") {
			t.Fatal("missing production identity", view)
		}
	}
	step(m, esc)
	if m.queryeditor.Results() != nil || m.dialog != nil || m.cancelQuery != nil {
		t.Fatal("cancellation executed SQL")
	}
	step(m, controlKey('b'))
	drive(step(m, tea.KeyPressMsg{Code: 'c'}))
	if m.clientName != "North" || !m.production || m.queryeditor.SQL() != "" || m.profileName != "warehouse" {
		t.Fatal("duplicate lost the guard or copied the draft")
	}
}

func TestClientAliasUsesSavedWorkspace(t *testing.T) {
	cfg := clientFixture(t)
	cfg.Clients[0].Aliases = config.ClientAliases{"prod": "warehouse"}
	cfg.Clients[1].Aliases = config.ClientAliases{"prod": "local"}
	open := func(selector string) *Model {
		t.Helper()
		index, err := cfg.ResolveConnection(selector)
		if err != nil {
			t.Fatal(err)
		}
		cfg.ActiveConnIndex = index
		m := NewWithDSN(cfg, "")
		t.Cleanup(func() { m.Close() })
		step(&m, tea.WindowSizeMsg{Width: 80, Height: 24})
		step(&m, m.connectCmd()())
		if m.pool == nil || m.connmanager.Active() {
			t.Fatal("explicit profile did not connect")
		}
		return &m
	}
	north := open("North/prod")
	if north.clientName != "North" || north.profileName != "warehouse" || !north.production || north.bookmarkProfile() != "North / warehouse" {
		t.Fatal("alias lost the saved profile or production guard")
	}
	if err := north.queries.Add("SELECT 11"); err != nil {
		t.Fatal(err)
	}
	first, ok := north.bookmarkStore()
	exact, south := open("warehouse"), open("South/prod")
	second, exactOK := exact.bookmarkStore()
	third, southOK := south.bookmarkStore()
	if !ok || !exactOK || !southOK || first != second || first == third || south.profileName != "local" {
		t.Fatal("alias changed bookmark scope")
	}
	if rows, err := exact.queries.Search(""); err != nil || len(rows) != 1 || rows[0].Query != "SELECT 11" {
		t.Fatal("alias did not share the saved profile history", rows, err)
	}
	if rows, err := south.queries.Search(""); err != nil || len(rows) != 0 {
		t.Fatal("history crossed clients on the same DSN", rows, err)
	}
	north.showClient("South")
	typeText(north, "South/prod")
	if matches := north.matches(); len(matches) != 1 || matches[0].action != "client-open" || matches[0].value != "local" {
		t.Fatal("picker did not match the alias to its saved profile", matches)
	}
	checkFrame(t, north, 32, 12)
}

func TestClientUnavailableAndUngrouped(t *testing.T) {
	cfg := clientFixture(t)
	cfg.Connections = append(cfg.Connections, cfg.Connections[0], config.Connection{Name: "plain", Env: "SESSION_FIXTURE"})
	cfg.ActiveConnIndex = 3
	cfg.Clients[0].Profiles = append(cfg.Clients[0].Profiles, "gone")
	cfg.Clients[0].Queries[0].Name = "deleted"
	cfg.Clients[0].Reports[0].Name = "expired"
	m, _ := configuredApp(t, cfg, "")
	if m.clientName != "" || m.profileName != "plain" || m.pool == nil || m.connmanager.Active() {
		t.Fatal("changed ungrouped startup")
	}
	entries, _ := m.paletteSource()
	var common bool
	for _, entry := range entries {
		if entry.action == "snippet" {
			common = common || entry.value == "SELECT 33"
			if entry.value == "SELECT 22" {
				t.Fatal("claimed snippet was offered outside South")
			}
		}
	}
	if !common {
		t.Fatal("unassigned snippet disappeared")
	}
	m.queryeditor.SetQuery("original")
	step(m, controlKey('b'))
	typeText(m, "sNorth")
	step(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.picker == nil || len(m.matches()) != 4 {
		t.Fatal("missing unavailable entries")
	}
	for i, entry := range m.matches() {
		if entry.action != "client-blocked" || i == 0 && !strings.HasPrefix(entry.title, "ambiguous") || i != 0 && !strings.HasPrefix(entry.title, "missing") {
			t.Fatal(entry)
		}
		if cmd := step(m, tea.KeyPressMsg{Code: tea.KeyEnter}); cmd != nil || m.picker == nil || len(m.tabs) != 1 || m.queryeditor.SQL() != "original" {
			t.Fatal("stale choice issued work or replaced the tab")
		}
		step(m, tea.KeyPressMsg{Code: tea.KeyDown})
	}
	step(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	typeText(m, "c")
	if cmd := step(m, tea.KeyPressMsg{Code: tea.KeyEnter}); cmd != nil || !m.connmanager.Active() {
		t.Fatal("connection list opened an ambiguous client profile")
	}
}

func TestClientReassignmentSkipsSavedDraft(t *testing.T) {
	cfg := clientFixture(t)
	cfg.Session = config.Session{Enabled: true, Drafts: true}
	m, _ := startSession(t, cfg)
	m.queryeditor.SetQuery("SELECT 'north only'")
	if err := m.SaveSession(); err != nil {
		t.Fatal(err)
	}
	cfg.Clients[0].Name = "Other"
	next, drive := configuredApp(t, cfg, "")
	if next.dialog == nil || !strings.Contains(ansi.Strip(next.View().Content), "Other / warehouse") {
		t.Fatal("restore review missing current owner")
	}
	drive(step(next, controlKey('y')))
	if !next.connmanager.Active() || next.dsn != "" || next.queryeditor.SQL() != "" {
		t.Fatal("restored a different client's draft")
	}
}

func TestClientDemoProfileStartsWithBlankEditor(t *testing.T) {
	cfg := clientFixture(t)
	t.Setenv("SESSION_FIXTURE", db.DemoDSN)
	m, drive := configuredApp(t, cfg, "")
	choose := step(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	drive(step(m, choose()))
	step(m, controlKey('b'))
	drive(step(m, tea.KeyPressMsg{Code: 'c'}))
	for _, tab := range m.tabs {
		if tab.pool == nil || tab.clientName != "North" || !tab.production ||
			tab.queryeditor.SQL() != "" || tab.queryeditor.Results() != nil || tab.tableview.TableName() != "" || tab.dialog != nil {
			t.Fatal("a grouped demo alias must not prefill or run the sample query")
		}
	}
}

func TestClientReassignmentSeparatesBookmarksAndLayouts(t *testing.T) {
	cfg := clientFixture(t)
	cfg.RememberLayouts = true
	m, drive := configuredApp(t, cfg, "")
	selectProfile := step(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	drive(step(m, selectProfile()))
	drive(step(m, sidebar.TableSelectedMsg{Schema: "main", Table: "Inventory"}))
	drive(m.reconnect())
	if m.clientName != "North" || !m.production || m.profileName != "warehouse" {
		t.Fatal("reconnect lost client ownership or the production guard")
	}
	drive(step(m, sidebar.TableSelectedMsg{Schema: "main", Table: "Inventory"}))
	before, ok := m.bookmarkStore()
	layout, err := m.tableLayoutStore()
	if !ok || err != nil || layout.path == "" || m.bookmarkProfile() != "North / warehouse" {
		t.Fatal("missing client identity")
	}
	cfg.Clients[0].Name = "Other"
	drive(m.openProfile(cfg.Connections[0]))
	drive(step(m, sidebar.TableSelectedMsg{Schema: "main", Table: "Inventory"}))
	after, ok := m.bookmarkStore()
	next, err := m.tableLayoutStore()
	if !ok || err != nil || next.path == "" || before == after || layout == next || m.bookmarkProfile() != "Other / warehouse" {
		t.Fatal("bookmark or layout identity crossed clients")
	}
}
