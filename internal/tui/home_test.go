package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
)

func openHome(t *testing.T, m *Model) {
	t.Helper()
	step(m, controlKey('b'))
	typeText(m, "0")
	if m.home == nil || m.prefix {
		t.Fatal("Ctrl+B 0 did not open Home")
	}
}

func TestHomeFirstRun(t *testing.T) {
	m, drive := plainApp(t, &config.Config{Home: true}, "")
	checkCues(t, m, panelSidebar, "No saved profiles", "Explore the demo", "Open Connections", "[Profiles]")
	for _, want := range []string{"[Favorites]", "[Queries]", "[Reports]", "[Profiles]"} {
		if cmd := step(m, tea.KeyPressMsg{Code: tea.KeyTab}); cmd != nil {
			t.Fatal("offline browsing issued a request")
		}
		checkCues(t, m, panelSidebar, want)
		if strings.Contains(m.View().Content, "Recent") {
			t.Fatal("disabled history was exposed")
		}
	}
	typeText(m, "c")
	if m.home != nil || !m.connmanager.Active() || !strings.Contains(checkFrame(t, m, 32, 12), "Home") {
		t.Fatal("cannot get to Home from Connections")
	}
	typeText(m, "H")
	if m.home == nil {
		t.Fatal("did not return to Home")
	}
	drive(step(m, tea.KeyPressMsg{Code: tea.KeyEnter}))
	if m.home != nil || m.connmanager.Active() || m.dsn != db.DemoDSN || m.pool == nil || m.queryeditor.SQL() != db.DemoQuery ||
		m.queryeditor.Results() != nil || m.tableview.TableName() != "" || m.cfg.History || m.cfg.Session.Enabled {
		t.Fatal("Home ran a query or enabled persistence")
	}
	path, _ := config.Path()
	if _, err := os.Stat(filepath.Dir(path)); !os.IsNotExist(err) {
		t.Fatal("unexpected local files after first run", err)
	}
}

func TestHomeClientsQueriesAndReports(t *testing.T) {
	cfg := clientFixture(t)
	cfg.Home = true
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	m, drive := configuredApp(t, cfg, "")
	key := func(k rune) { drive(step(m, tea.KeyPressMsg{Code: k})) }
	frame := checkFrame(t, m, 80, 24)
	if !strings.Contains(frame, "PROD North / warehouse") || !strings.Contains(frame, "South / local") ||
		strings.Contains(frame, "SESSION_FIXTURE") || strings.Contains(frame, "private-target") {
		t.Fatal(frame)
	}
	key(tea.KeyTab)
	key(tea.KeyTab)
	frame = checkFrame(t, m, 80, 24)
	if !strings.Contains(frame, "North / Orders") || !strings.Contains(frame, "South / Orders") || !strings.Contains(frame, "common") || strings.Contains(frame, "SELECT") {
		t.Fatal(frame)
	}
	key(tea.KeyEnter)
	if m.home == nil || m.hasTarget() || m.queryeditor.SQL() != "" {
		t.Fatal("a snippet inferred a target")
	}
	key(tea.KeyTab)
	key(tea.KeyEnter)
	frame = checkFrame(t, m, 80, 24)
	if m.home.description == nil || !strings.Contains(frame, "north · int") || strings.Contains(frame, "template-literal") || m.pool != nil {
		t.Fatal(frame)
	}
	key(tea.KeyEscape)
	if m.home.sections[m.home.section] != "Reports" {
		t.Fatal("offline review lost the reports list")
	}
	key(tea.KeyTab)
	key(tea.KeyTab)
	key(tea.KeyEnter)
	if m.home != nil || m.clientName != "North" || !m.production || m.pool == nil {
		t.Fatal("selected wrong target or guard")
	}
	typeText(m, ":")
	m.queryeditor.SetQuery("SELECT 'keep'")
	north, old := m.workspace, m.sqlBuffer
	openHome(t, m)
	key(tea.KeyTab)
	key(tea.KeyTab)
	key(tea.KeyDown)
	key(tea.KeyEnter)
	if m.home == nil || m.sqlBuffer != old || m.queryeditor.SQL() != "SELECT 'keep'" {
		t.Fatal("another client's query reached the editor")
	}
	key(tea.KeyUp)
	key(tea.KeyEnter)
	if m.home != nil || m.activePanel != panelQuery || m.sqlBuffer == old || old.queryeditor.SQL() != "SELECT 'keep'" ||
		m.queryeditor.SQL() != "SELECT 11" || m.queryeditor.Results() != nil {
		t.Fatal("the snippet changed the existing draft or ran SQL")
	}
	key(tea.KeyF5)
	if m.dialog == nil || m.dialog.mode != runDialog || m.cancelQuery != nil {
		t.Fatal("missing production review")
	}
	key(tea.KeyEscape)
	openHome(t, m)
	for range 3 {
		key(tea.KeyTab)
	}
	key(tea.KeyDown)
	key(tea.KeyEnter)
	if m.home == nil || m.home.description == nil || m.dialog != nil {
		t.Fatal("another client's report reached the live form")
	}
	key(tea.KeyEscape)
	key(tea.KeyUp)
	key(tea.KeyEnter)
	if m.dialog == nil || m.dialog.report == nil || m.dialog.report.stage != editingReport || !m.dialog.report.target.production ||
		m.dialog.report.name != "north-sales" || m.queryeditor.Results() != nil {
		t.Fatal("missing guarded report form")
	}
	key(tea.KeyEscape)
	openHome(t, m)
	key(tea.KeyDown)
	key(tea.KeyEnter)
	if m.clientName != "South" || len(m.tabs) != 2 || m.workspace == north || m.queryeditor.SQL() != "" {
		t.Fatal("selecting a new client reused an open tab")
	}
	openHome(t, m)
	key(tea.KeyLeft)
	key(tea.KeyUp)
	key(tea.KeyEnter)
	if m.workspace != north || m.queryeditor.SQL() != "SELECT 11" || m.activePanel != panelQuery {
		t.Fatal("resuming the first tab lost its draft")
	}
}

func TestHomeHistoryAndFavorites(t *testing.T) {
	cfg := clientFixture(t)
	cfg.Home = true
	m, drive := configuredApp(t, cfg, "")
	key := func(k rune) { drive(step(m, tea.KeyPressMsg{Code: k})) }
	key(tea.KeyEnter)
	const older, latest = "SELECT 'first'", "SELECT\n'current'"
	for _, err := range []error{m.queries.Add(older), m.queries.Toggle(older), m.queries.Add(latest),
		m.favorites.store.Set(db.TableInfo{Schema: "main", Name: "Inventory"}, true)} {
		if err != nil {
			t.Fatal(err)
		}
	}
	openHome(t, m)
	late := step(m, tea.KeyPressMsg{Code: tea.KeyTab})
	key(tea.KeyTab)
	drive(late)
	if m.home.section != 2 || strings.Contains(checkFrame(t, m, 80, 24), "first") {
		t.Fatal("late favorite replaced a different section")
	}
	key(tea.KeyLeft)
	frame := checkFrame(t, m, 80, 24)
	if !strings.Contains(frame, "main.Inventory") || !strings.Contains(frame, older) || strings.Contains(frame, "current") {
		t.Fatal(frame)
	}
	key(tea.KeyEnter)
	if m.home != nil || m.tableview.TableName() != "Inventory" || m.activePanel != panelMain {
		t.Fatal("selected favorite did not open")
	}
	openHome(t, m)
	key(tea.KeyLeft)
	if len(m.home.matches) != 2 || m.home.matches[0].value != latest {
		t.Fatal("history did not show newest first")
	}
	key(tea.KeyEnter)
	if m.queryeditor.SQL() != latest || m.queryeditor.Results() != nil || m.activePanel != panelQuery {
		t.Fatal("did not restore exact SQL as an idle draft")
	}
	openHome(t, m)
	key(tea.KeyDown)
	key(tea.KeyEnter)
	openHome(t, m)
	key(tea.KeyTab)
	if len(m.home.matches) != 0 {
		t.Fatal("other client received favorites for the same database")
	}
	key(tea.KeyLeft)
	key(tea.KeyLeft)
	key(tea.KeyLeft)
	if m.home.sections[m.home.section] != "Recent" || len(m.home.matches) != 0 {
		t.Fatal("other client received SQL for the same database")
	}
}

func TestHomeLongListMouseAndFilter(t *testing.T) {
	cfg, _ := sessionFixture(t)
	cfg.Home, cfg.Session.Enabled = true, false
	cfg.Connections = cfg.Connections[:1]
	for i := range 100 {
		cfg.Connections = append(cfg.Connections, config.Connection{Name: fmt.Sprintf("東京-%03d-👩‍💻", i), Env: "SESSION_FIXTURE", Production: true})
	}
	cfg.Clients = []config.Client{{Name: strings.Repeat("Cafe\u0301", 10), Profiles: []string{cfg.Connections[1].Name}}}
	m, drive := configuredApp(t, cfg, "")
	if m.View().MouseMode != tea.MouseModeCellMotion {
		t.Fatal("mouse disabled")
	}
	for _, width := range []int{32, 33, 43, 56, 80, 144} {
		frame := checkFrame(t, m, width, 12)
		if !strings.Contains(frame, "PROD") || !strings.Contains(frame, "東京") {
			t.Fatal(frame)
		}
		for _, line := range strings.Split(frame, "\n") {
			if ansi.StringWidth(line) != width {
				t.Fatal("uneven row", line)
			}
		}
	}
	checkFrame(t, m, 32, 12)
	step(m, tea.KeyPressMsg{Code: tea.KeyEnd})
	step(m, tea.MouseWheelMsg{Button: tea.MouseWheelUp})
	if m.home.row != 99 {
		t.Fatal("wheel did not move")
	}
	step(m, tea.KeyPressMsg{Code: tea.KeyPgUp})
	if m.home.row >= 99 || m.home.row == 0 {
		t.Fatal("page up did not move a page")
	}
	step(m, tea.KeyPressMsg{Code: tea.KeyHome})
	typeText(m, "/東京-083")
	step(m, tea.PasteMsg{Content: "👩‍💻"})
	step(m, tea.KeyPressMsg{Code: tea.KeyBackspace})
	if m.home.filter != "東京-083" || len(m.home.matches) != 1 {
		t.Fatal("lost grapheme or filtered profile")
	}
	click := func(label string) {
		t.Helper()
		for y, line := range strings.Split(ansi.Strip(m.View().Content), "\n") {
			if left, _, ok := strings.Cut(line, label); ok {
				drive(step(m, tea.MouseClickMsg{X: ansi.StringWidth(left), Y: y, Button: tea.MouseLeft}))
				return
			}
		}
		t.Fatal("missing click target", label)
	}
	click(" >")
	if m.home.section != 1 {
		t.Fatal("compact section navigation failed")
	}
	checkFrame(t, m, 80, 24)
	click("Profiles")
	step(m, tea.KeyPressMsg{Code: tea.KeyEnd})
	click("東京-099")
	if m.home != nil || m.profileName != "東京-099-👩‍💻" || !m.production || m.pool == nil || cfg.ActiveConnIndex != 0 {
		t.Fatal("scrolled click opened wrong profile or changed the remembered selection")
	}
}

func TestHomeLaunchWithSessionAndExplicitTarget(t *testing.T) {
	cfg, path := sessionFixture(t)
	first, _ := startSession(t, cfg)
	first.queryeditor.SetQuery("SELECT 'session draft'")
	saveAndRead(t, first, path)
	cfg.Home = true
	m, drive := configuredApp(t, cfg, "")
	if m.home != nil || m.dialog == nil || m.dialog.mode != restoreDialog || m.hasTarget() {
		t.Fatal("Home bypassed session review")
	}
	drive(step(m, tea.KeyPressMsg{Code: tea.KeyEscape}))
	if m.home == nil || m.hasTarget() || strings.Contains(checkFrame(t, m, 80, 24), "session draft") {
		t.Fatal("skipping session review did not return to an offline Home")
	}
	// The CLI passes --conn via the selected index and an empty DSN.
	cfg.ActiveConnIndex = 1
	explicit := NewWithDSN(cfg, "")
	defer explicit.Close()
	if explicit.home != nil || explicit.profileName != "local" || !explicit.hasTarget() || explicit.sessionPath != "" {
		t.Fatal("Home intercepted the explicit saved profile")
	}
}

func TestHomeInvalidProfilesAndHiddenActions(t *testing.T) {
	cfg := &config.Config{Home: true, Connections: []config.Connection{
		{Name: "duplicate", Env: "FIRST"}, {Name: "duplicate", Env: "SECOND"}, {Name: "invalid"},
		{Name: "postgres://private@example.invalid", Env: "HIDDEN"},
	}, Clients: []config.Client{{Name: "North", Profiles: []string{"missing", "duplicate"}}}}
	m, _ := plainApp(t, cfg, "")
	frame := checkFrame(t, m, 80, 24)
	for _, text := range []string{"missing", "ambiguous", "Invalid profile", "invalid"} {
		if !strings.Contains(frame, text) {
			t.Fatal(frame)
		}
	}
	if strings.Contains(frame, "private") || strings.Contains(frame, "HIDDEN") {
		t.Fatal("invalid name or credential reference exposed")
	}
	for range len(m.home.items) {
		if cmd := step(m, tea.KeyPressMsg{Code: tea.KeyEnter}); cmd != nil || m.home == nil || m.hasTarget() {
			t.Fatal("opened a stale or ambiguous profile")
		}
		step(m, tea.KeyPressMsg{Code: tea.KeyDown})
	}
	step(m, tea.WindowSizeMsg{Width: 31, Height: 12})
	typeText(m, "s")
	if m.home == nil || m.hasTarget() {
		t.Fatal("demo opened behind resize message")
	}
}

func TestHomeFavoritesWithHistoryOff(t *testing.T) {
	cfg := clientFixture(t)
	cfg.Home, cfg.History = true, false
	m, drive := configuredApp(t, cfg, "")
	drive(step(m, tea.KeyPressMsg{Code: tea.KeyEnter}))
	object := db.TableInfo{Schema: "main", Name: "Inventory"}
	if err := m.favorites.store.Set(object, true); err != nil {
		t.Fatal(err)
	}
	openHome(t, m)
	drive(step(m, tea.KeyPressMsg{Code: tea.KeyTab}))
	if frame := checkFrame(t, m, 80, 24); !strings.Contains(frame, "main.Inventory") || strings.Contains(frame, "Recent") {
		t.Fatal(frame)
	}
	path, _ := config.Path()
	if _, err := os.Stat(filepath.Join(filepath.Dir(path), "history.db")); !os.IsNotExist(err) {
		t.Fatal("object favorites opened disabled SQL history")
	}
	late := step(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	step(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	drive(late)
	if m.picker != nil || m.tableview.TableName() != "" || m.activePanel != panelSidebar {
		t.Fatal("cancelled favorite check moved focus")
	}
}
