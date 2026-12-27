package tui

import (
	"bytes"
	"fmt"
	"os"
	"reflect"
	"runtime"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/lealencar/lazydb/internal/config"
)

func clientChoice(t *testing.T, m *Model, choices ...string) {
	t.Helper()
	for _, choice := range choices {
		typeText(m, choice)
		if cmd := step(m, tea.KeyPressMsg{Code: tea.KeyEnter}); cmd != nil || m.clients == nil {
			t.Fatalf("unexpected action after %q\n%s", choice, ansi.Strip(m.View().Content))
		}
	}
}

func TestManageClientsBeforeConnecting(t *testing.T) {
	cfg := &config.Config{ActiveConnIndex: -1, History: true, Connections: []config.Connection{
		{Name: "server", Host: "private-host", Username: "private-user", Password: "private-value", Database: "private-db", Port: 5432},
		{Name: "live", Keyring: "dsn-0123456789abcdef0123456789abcdef", Production: true},
		{Name: "backup", Env: "UNSET_REFERENCE"},
	}}
	m, _ := plainApp(t, cfg, "")
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	path, _ := config.Path()
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	checkCues(t, m, panelSidebar, "^E clients")
	step(m, tea.KeyPressMsg{Code: tea.KeyDown})
	step(m, controlKey('e'))
	checkCues(t, m, panelSidebar, "> Create client", "Change production guard", "esc close")
	clientChoice(t, m, "create")
	checkCues(t, m, panelSidebar, "Choose profile", "server", "> PROD live", "Ungrouped")
	clientChoice(t, m, "live")
	step(m, tea.PasteMsg{Content: "postgres://private-value@host"})
	checkCues(t, m, panelSidebar, "public name only")
	clientChoice(t, m, "北部")
	checkCues(t, m, panelSidebar, "Review change", "PROD", "北部", "ctrl+y save", "esc back")
	view := checkFrame(t, m, 80, 24)
	for _, forbidden := range []string{"private-", "dsn-", "UNSET_REFERENCE", "postgres://"} {
		if strings.Contains(view, forbidden) {
			t.Fatal("review included private details")
		}
	}
	clientChoice(t, m, "y")
	step(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	checkCues(t, m, panelSidebar, "> 北部_", "enter preview")
	if saved, err := config.Load(); err != nil || len(saved.Clients) != 0 || len(cfg.Clients) != 0 {
		t.Fatal("preview or cancel changed ownership")
	}
	clientChoice(t, m, "")
	step(m, controlKey('y'))
	checkCues(t, m, panelSidebar, "Saved", "No connection opened")
	after, err := os.Stat(path)
	if err != nil || os.SameFile(before, after) || runtime.GOOS != "windows" && after.Mode().Perm()&0077 != 0 {
		t.Fatal("expected a private atomic replacement")
	}

	clientChoice(t, m, "assign", "backup", "北部")
	step(m, controlKey('y'))
	clientChoice(t, m, "create", "server", "北部")
	checkCues(t, m, panelSidebar, "Client already exists")
	step(m, controlKey('u'))
	clientChoice(t, m, "South")
	step(m, controlKey('y'))
	clientChoice(t, m, "rename", "South", "south")
	step(m, controlKey('y'))
	saved, err := config.Load()
	if err != nil || !reflect.DeepEqual(saved, cfg) || cfg.ClientForProfile("live") != "北部" ||
		cfg.ClientForProfile("backup") != "北部" || cfg.ClientForProfile("server") != "south" ||
		cfg.ActiveConnIndex != -1 || !cfg.History || cfg.Connections[0].Password != "private-value" ||
		cfg.Connections[1].Keyring != "dsn-0123456789abcdef0123456789abcdef" {
		t.Fatal("unexpected profile changes")
	}
	step(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if !m.connmanager.Active() || m.pool != nil || m.dsn != "" || len(m.tabs) != 1 {
		t.Fatal("managing clients opened a connection")
	}
	checkCues(t, m, panelSidebar, "> PROD 北部 / live")
	step(m, tea.KeyPressMsg{Code: tea.KeyUp})
	checkCues(t, m, panelSidebar, "> south / server")
}

func TestClientMovePinsRunningTab(t *testing.T) {
	cfg := clientFixture(t)
	cfg.Connections[0].Production = false
	cfg.Connections = append(cfg.Connections, config.Connection{Name: "other", Env: "CLIENT_OTHER"})
	cfg.Clients[0].Profiles = append(cfg.Clients[0].Profiles, "other")
	cfg.Session = config.Session{Enabled: true, Drafts: true}
	cfg.ActiveConnIndex = -1
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	m, drive := startSession(t, cfg)
	typeText(m, ":")
	const query = "SELECT 'private-result'"
	run := startSQL(t, m, query)
	tab, target := m.workspace, m.targetKey()
	step(m, controlKey('b'))
	typeText(m, "sSouth")
	enter, esc := tea.KeyPressMsg{Code: tea.KeyEnter}, tea.KeyPressMsg{Code: tea.KeyEscape}
	step(m, enter)
	if view := checkFrame(t, m, 32, 12); !strings.Contains(view, "^E manage") {
		t.Fatal(view)
	}
	step(m, controlKey('e'))
	clientChoice(t, m, "move", "warehouse", "South")
	view := checkFrame(t, m, 80, 24)
	for _, text := range []string{"North / warehouse", "South", "History and saved layouts", "stay pinned", "ctrl+y save"} {
		if !strings.Contains(view, text) || strings.Contains(view, "private-result") {
			t.Fatal(view)
		}
	}
	step(m, enter)
	step(m, esc)
	if cfg.ClientForProfile("warehouse") != "North" || m.clients.list.filter != "South" {
		t.Fatal("back lost filter or applied move")
	}
	step(m, enter)
	step(m, controlKey('y'))
	if m.workspace != tab || m.targetKey() != target || !m.pinned(tab) || tab.cancelQuery == nil || tab.clientName != "North" ||
		tab.queryeditor.SQL() != query || m.activePanel != panelQuery || len(m.tabs) != 1 {
		t.Fatal("move retargeted a running tab")
	}
	saved, err := config.Load()
	if err != nil || saved.ValidateClients() != nil || saved.ActiveConnIndex != -1 || cfg.ActiveConnIndex != 0 ||
		saved.ClientForProfile("warehouse") != "South" || saved.ClientForProfile("other") != "North" {
		t.Fatal("move changed startup selection or lost single ownership")
	}
	drive(run)
	if tab.cancelQuery != nil || tab.queryeditor.Results() == nil || m.clients == nil {
		t.Fatal("lost in-flight result or manager focus")
	}
	if err := m.SaveSession(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(m.sessionPath); !os.IsNotExist(err) {
		t.Fatal("stale tab was offered for restore under its new owner")
	}
	step(m, esc)
	if m.picker.client != "South" {
		t.Fatal("did not return to destination")
	}
	typeText(m, "Orders")
	step(m, enter)
	if m.queryeditor.SQL() != query || m.picker == nil {
		t.Fatal("pinned tab used the new client's snippet")
	}
	step(m, esc)
	step(m, controlKey('k'))
	if view := checkFrame(t, m, 80, 24); !strings.Contains(view, "Pinned") {
		t.Fatal(view)
	}
	for _, entry := range m.matches() {
		if entry.action == "snippet" && entry.value != "SELECT 33" {
			t.Fatal("pinned tab inherited client snippets")
		}
	}
	step(m, esc)
	drive(m.openProfile(cfg.Connections[0]))
	if m.clientName != "South" || m.targetKey() == target || m.queryeditor.SQL() != "" || tab.queryeditor.SQL() != query {
		t.Fatal("explicit open reused the pinned identity")
	}
}

func TestManageProductionAcrossAliases(t *testing.T) {
	cfg := clientFixture(t)
	cfg.Connections[0].Production = false
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	m, drive := configuredApp(t, cfg, "")
	drive(m.openProfile(cfg.Connections[0]))
	m.connmanager.SetActive(false)
	first := m.workspace
	drive(m.openProfile(cfg.Connections[1]))
	step(m, controlKey('k'))
	clientChoice(t, m, "manage", "guard", "warehouse")
	step(m, controlKey('y'))
	if !m.production || !first.production || !cfg.Connections[0].Production || cfg.Connections[1].Production {
		t.Fatal("guard did not reach active aliases or changed an unrelated saved flag")
	}
	clientChoice(t, m, "guard", "warehouse")
	if view := checkFrame(t, m, 32, 12); !strings.Contains(view, "PROD on -> off") || !strings.Contains(view, "ctrl+y save") {
		t.Fatal(view)
	}
	clientChoice(t, m, "y")
	if !cfg.Connections[0].Production {
		t.Fatal("relaxed guard without Ctrl+Y")
	}
	step(m, controlKey('y'))
	saved, err := config.Load()
	if err != nil || saved.Connections[0].Production || cfg.Connections[0].Production || !first.production || !m.production {
		t.Fatal("turning the guard off affected a live tab")
	}
	step(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	step(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	drive(m.reconnect())
	step(m, controlKey('b'))
	drive(step(m, tea.KeyPressMsg{Code: 'c'}))
	typeText(m, ":SELECT 1")
	drive(step(m, tea.KeyPressMsg{Code: tea.KeyF5}))
	if !m.production || m.dialog == nil || m.dialog.mode != runDialog || m.cancelQuery != nil {
		t.Fatal("a duplicate of a reconnected tab bypassed the SQL review")
	}
}

func TestManageProductionIgnoresUnresolvedTargets(t *testing.T) {
	first := &workspace{profileName: "orders"}
	other := &workspace{profileName: "billing"}
	m := &Model{tabs: []*workspace{first, other}}
	m.protectProfile("orders")
	if !first.production || other.production {
		t.Fatal("unresolved tabs were treated as aliases")
	}
}

func TestMoveLastProfileFollowsClientValidation(t *testing.T) {
	cfg := clientFixture(t)
	expected := *cfg
	expected.Clients = []config.Client{cfg.Clients[0], cfg.Clients[1]}
	expected.Clients[0].Profiles = []string{"warehouse", "local"}
	expected.Clients[1].Profiles = []string{}
	move := clientChange{action: moveProfile, profile: "local", from: "South", to: "North"}
	next, err := move.proposed(cfg)
	if valid := expected.ValidateClients() == nil; valid != (err == nil) || valid && !reflect.DeepEqual(next.Clients, expected.Clients) {
		t.Fatal("move must follow the workspace ownership rules and preserve saved resources")
	}
	if cfg.ClientForProfile("local") != "South" {
		t.Fatal("preview changed the saved owner")
	}
}

func TestClientChangeRollback(t *testing.T) {
	cfg := clientFixture(t)
	cfg.Connections = append(cfg.Connections, config.Connection{Name: "new", Env: "NEW_PROFILE"})
	cfg.Clients[0].Profiles = append(cfg.Clients[0].Profiles, "new")
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	move := clientChange{action: moveProfile, profile: "new", from: "North", to: "South"}
	if _, err := (clientChange{action: moveProfile, profile: "new", to: "South"}).proposed(cfg); err == nil {
		t.Fatal("assignment ignored the old owner")
	}
	cfg.Clients[1].Profiles = append(cfg.Clients[1].Profiles, "new")
	if _, err := move.proposed(cfg); err == nil {
		t.Fatal("accepted multiple owners")
	}
	cfg.Clients[1].Profiles = cfg.Clients[1].Profiles[:1]
	cfg.Connections[0].Password = "external-change"
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	cfg.Connections[0].Password = ""
	if err := move.save(cfg); err == nil {
		t.Fatal("overwrote a newer file")
	}
	// A malformed unrelated keyring entry is readable but Save refuses
	// to write it. Exercise rollback after building the proposed slices.
	path, _ := config.Path()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	raw = bytes.Replace(raw, []byte(`"password": "external-change"`), []byte(`"keyring": "private-invalid"`), 1)
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err = config.Load()
	if err != nil {
		t.Fatal(err)
	}
	m, _ := configuredApp(t, cfg, "")
	step(m, controlKey('e'))
	clientChoice(t, m, "move", "new", "South")
	step(m, controlKey('y'))
	view := checkFrame(t, m, 32, 12)
	if !strings.Contains(view, "Save failed") || strings.Contains(view, "private-invalid") {
		t.Fatal(view)
	}
	after, err := os.ReadFile(path)
	original, loadErr := config.Load()
	if err != nil || loadErr != nil || !bytes.Equal(raw, after) || !reflect.DeepEqual(cfg, original) || cfg.ClientForProfile("new") != "North" {
		t.Fatal("save failure changed disk or memory")
	}
}

func TestClientManagerUnavailable(t *testing.T) {
	cfg := &config.Config{ActiveConnIndex: -1, Clients: []config.Client{{Name: "North", Profiles: []string{"missing"}}}}
	cfg.Connections = []config.Connection{{Name: "copy", Env: "ONE"}, {Name: "copy", Env: "TWO"}, {Name: "bad"}}
	for i := range 28 {
		cfg.Connections = append(cfg.Connections, config.Connection{Name: fmt.Sprintf("東京-%02d", i), Env: "DUMMY"})
	}
	m, _ := plainApp(t, cfg, "")
	step(m, controlKey('e'))
	clientChoice(t, m, "guard")
	for _, term := range []string{"copy", "bad", "missing"} {
		clientChoice(t, m, term)
		checkCues(t, m, panelSidebar, "! Check config.json", "esc back")
		step(m, controlKey('u'))
	}
	step(m, tea.KeyPressMsg{Code: tea.KeyEnd})
	checkCues(t, m, panelSidebar, "> Missing", "32/32")
	step(m, tea.KeyPressMsg{Code: tea.KeyPgUp})
	checkCues(t, m, panelSidebar, "> 東京-23", "27/32")
	step(m, tea.PasteMsg{Content: strings.Repeat("東京", 20) + "tail"})
	checkCues(t, m, panelSidebar, "tail_", "No matches", "esc back")
	step(m, controlKey('u'))
	clientChoice(t, m, "東京-21")
	checkCues(t, m, panelSidebar, "東京-21", "ctrl+y save")
	if view := checkFrame(t, m, 32, 12); !strings.Contains(view, "up/down scroll") {
		t.Fatal(view)
	}
	step(m, tea.KeyPressMsg{Code: tea.KeyEnd})
	checkCues(t, m, panelSidebar, "unchanged", "ctrl+y save")
	step(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	checkCues(t, m, panelSidebar, "> 東京-21", "東京-21_")
}
