package tui

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/zalando/go-keyring"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/sshtunnel"
	"github.com/lealencar/lazydb/internal/tui/components/connmanager"
	"github.com/lealencar/lazydb/internal/tui/components/sidebar"
	"github.com/lealencar/lazydb/internal/tui/components/tableview"
)

func sessionFixture(t *testing.T) (*config.Config, string) {
	t.Helper()
	dir := t.TempDir()
	for _, key := range []string{"HOME", "APPDATA", "USERPROFILE", "XDG_CONFIG_HOME"} {
		t.Setenv(key, dir)
	}
	path := filepath.Join(dir, "private-target.db")
	fixture, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer fixture.Close()
	if _, err = fixture.Exec(`CREATE TABLE Inventory(ID INTEGER PRIMARY KEY, Kind TEXT, Note TEXT);
		INSERT INTO Inventory VALUES (1, 'blue', 'private-row'), (2, 'green', NULL);`); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SESSION_FIXTURE", config.SQLiteDSN(path))
	cfg := &config.Config{
		Session: config.Session{Enabled: true, Drafts: true, FilterValues: true},
		Connections: []config.Connection{
			{Name: "warehouse", Env: "SESSION_FIXTURE"},
			{Name: "local", Driver: "sqlite", Database: path},
		},
	}
	cfgPath, err := config.Path()
	if err != nil {
		t.Fatal(err)
	}
	return cfg, filepath.Join(filepath.Dir(cfgPath), "session.json")
}

func startSession(t *testing.T, cfg *config.Config) (*Model, func(tea.Cmd)) {
	t.Helper()
	m, dispatch := configuredApp(t, cfg, "")
	if !m.connmanager.Active() || m.dsn != "" {
		t.Fatal("first launch must wait for a profile")
	}
	enter := step(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	dispatch(step(m, enter()))
	dispatch(step(m, sidebar.TableSelectedMsg{Schema: "main", Table: "Inventory"}))
	if !m.tableview.DataActive() {
		t.Fatal("fixture not open")
	}
	return m, dispatch
}

func saveAndRead(t *testing.T, m *Model, path string) string {
	t.Helper()
	if err := m.SaveSession(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestSessionRoundTrip(t *testing.T) {
	cfg, path := sessionFixture(t)
	m, dispatch := startSession(t, cfg)
	typeText(m, "lfblue")
	dispatch(step(m, tea.KeyPressMsg{Code: tea.KeyEnter}))
	dispatch(step(m, tea.KeyPressMsg{Code: 's'}))
	typeText(m, "P")
	m.customHeight, m.customWidth = 13, 22
	typeText(m, ":")
	const draft = "DELETE FROM Inventory\nWHERE Kind = 'blue';"
	m.queryeditor.SetQuery(draft)
	step(m, controlKey('b'))
	dispatch(step(m, tea.KeyPressMsg{Code: 'c'}))
	m.queryeditor.SetQuery("SELECT 2")
	dispatch(step(m, connmanager.ConnectionSelectedMsg{Conn: cfg.Connections[1]}))
	dispatch(step(m, sidebar.TableSelectedMsg{Schema: "main", Table: "Inventory"}))
	typeText(m, "2b")
	m.activate(0)
	raw := saveAndRead(t, m, path)
	if strings.Contains(raw, "private-row") || strings.Contains(raw, "private-target") || strings.Contains(raw, "SESSION_FIXTURE") {
		t.Fatal("result or connection details in snapshot")
	}
	// A reordered config must not redirect a tab. Honor current guards.
	cfg.Connections[0], cfg.Connections[1] = cfg.Connections[1], cfg.Connections[0]
	cfg.Connections[1].Production = true
	next, drive := configuredApp(t, cfg, "")
	if next.dsn != "" || next.pool != nil || next.dialog == nil || next.dialog.mode != restoreDialog {
		t.Fatal("restored before approval")
	}
	for _, width := range []int{32, 80} {
		step(next, tea.WindowSizeMsg{Width: width, Height: 24})
		frame := next.View().Content
		for _, line := range strings.Split(frame, "\n") {
			if ansi.StringWidth(line) > width {
				t.Fatalf("review exceeds %d cells", width)
			}
		}
		screen := ansi.Strip(frame)
		if !strings.Contains(screen, "PROD") || !strings.Contains(screen, "warehouse") ||
			strings.Contains(screen, "DELETE") || strings.Contains(screen, "blue") {
			t.Fatal("unsafe or incomplete restore review")
		}
	}
	drive(step(next, controlKey('y')))
	if len(next.tabs) != 3 || next.current != 0 || !next.production || next.profileName != "warehouse" || next.queryeditor.SQL() != draft ||
		next.queryeditor.Results() != nil || next.dialog != nil || next.cancelQuery != nil {
		t.Fatal("lost tab identity or ran a draft")
	}
	if next.activePanel != panelQuery || !next.showQuery || next.leftWidth() != 22 || next.queryHeight != 13 {
		t.Fatal("lost layout or editor focus")
	}
	view := next.tableview.Bookmark()
	grid, _ := next.tableview.Record()
	if view.Pin != "Kind" || view.Query.Sort != "Kind" || len(view.Query.Filters) != 1 || !view.Query.Filters[0].UserInput ||
		grid.Data == nil || len(grid.Data.Rows) != 1 || grid.Data.Rows[0][1] != "blue" {
		t.Fatalf("wrong table view: %+v", view)
	}
	if duplicate := next.tabs[1]; duplicate.profileName != "warehouse" || duplicate.queryeditor.SQL() != "SELECT 2" ||
		duplicate.queryeditor.Results() != nil || duplicate.pool == nil || duplicate.pool == next.pool {
		t.Fatal("duplicate shared state or lost its draft")
	}
	if other := next.tabs[2]; other.profileName != "local" || !other.hideExplorer || other.tableview.ActiveTab() != tableview.TabStructure {
		t.Fatal("background tab misrouted or lost layout")
	}
	drive(step(next, tea.KeyPressMsg{Code: tea.KeyF5}))
	if next.dialog == nil || next.dialog.mode != runDialog || next.dialog.sql != draft {
		t.Fatal("restored editor bypassed production guard")
	}
}

func TestSessionSensitiveOptionsAndRowValues(t *testing.T) {
	cfg, path := sessionFixture(t)
	m, dispatch := startSession(t, cfg)
	typeText(m, "ll")
	dispatch(step(m, tea.KeyPressMsg{Code: '='}))
	typeText(m, ":")
	m.queryeditor.SetQuery("SELECT Note FROM Inventory")
	dispatch(step(m, tea.KeyPressMsg{Code: tea.KeyF5}))
	if m.queryeditor.Results() == nil {
		t.Fatal("missing query result fixture")
	}
	for _, text := range []string{"SELECT 'postgres://u:secret@host/db'", "SELECT 1 --dsn=secret", "SELECT 'password=secret'", strings.Repeat("x", maxDraftBytes+1)} {
		m.queryeditor.SetQuery(text)
		raw := saveAndRead(t, m, path)
		if strings.Contains(raw, "private-row") || strings.Contains(raw, "secret") || strings.Contains(raw, "draft") || !strings.Contains(raw, "select_only") {
			t.Fatal("saved row-derived filter, result or unsafe text")
		}
	}
	m.queryeditor.SetQuery("SELECT 'private-draft'")
	step(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	m.focus(panelMain)
	typeText(m, "fprivate-filter")
	dispatch(step(m, tea.KeyPressMsg{Code: tea.KeyEnter}))
	raw := saveAndRead(t, m, path)
	if !strings.Contains(raw, "private-filter") || !strings.Contains(raw, "private-draft") {
		t.Fatal("explicit options did not retain typed text")
	}
	cfg.Session = config.Session{Enabled: true}
	next, drive := configuredApp(t, cfg, "")
	if data, err := os.ReadFile(path); err != nil || strings.Contains(string(data), "private-") {
		t.Fatal("revoked text permissions left sensitive data on disk")
	}
	drive(step(next, controlKey('y')))
	selected, ok := next.sidebar.SelectedTable()
	if !ok || selected.Table != "Inventory" || next.tableview.TableName() != "" || next.queryeditor.SQL() != "" {
		t.Fatal("restored disabled text or silently broadened the query")
	}
	if raw := saveAndRead(t, m, path); strings.Contains(raw, "private-") {
		t.Fatal("session.enabled implied consent to retain free-form text")
	}
	dispatch(m.applyQuery(db.TableQuery{}))
	dispatch(m.addFilter(db.Filter{Column: "Note", Op: db.OpNotNull, UserInput: true}))
	if raw := saveAndRead(t, m, path); !strings.Contains(raw, "IS NOT NULL") {
		t.Fatal("lost operand-free filter")
	}
}

func TestSessionSkipsRemovedChangedAndAmbiguousProfiles(t *testing.T) {
	cfg, path := sessionFixture(t)
	m, dispatch := startSession(t, cfg)
	m.queryeditor.SetQuery("SELECT 'keep-with-warehouse'")
	dispatch(step(m, connmanager.ConnectionSelectedMsg{Conn: cfg.Connections[1]}))
	m.activate(0)
	saveAndRead(t, m, path)
	cfg.RemoveConnection(0)
	next, drive := configuredApp(t, cfg, "")
	drive(step(next, controlKey('y')))
	if len(next.tabs) != 1 || next.profileName != "local" || next.queryeditor.SQL() != "" || next.tableview.TableName() != "" {
		t.Fatal("removed profile reassigned to new index")
	}
	for _, mode := range []string{"retargeted", "duplicate", "deleted"} {
		t.Run(mode, func(t *testing.T) {
			saveAndRead(t, m, path)
			changed := *cfg
			changed.Connections = []config.Connection{{Name: "local", Env: "SESSION_FIXTURE"}}
			switch mode {
			case "retargeted":
				t.Setenv("SESSION_FIXTURE", config.SQLiteDSN(filepath.Join(t.TempDir(), "other.db")))
			case "duplicate":
				changed.Connections = append(changed.Connections, changed.Connections[0])
			case "deleted":
				changed.Connections[0].Name = "other"
			}
			candidate := New(&changed)
			defer candidate.Close()
			if candidate.dialog != nil && step(&candidate, controlKey('y')) != nil {
				t.Fatal("unexpected connection command")
			}
			if !candidate.connmanager.Active() || candidate.dsn != "" {
				t.Fatal("fell back to active index")
			}
			if mode != "retargeted" {
				if _, err := os.Stat(path); !os.IsNotExist(err) {
					t.Fatal("kept a deleted or ambiguous profile")
				}
			}
		})
	}
	if raw := saveAndRead(t, m, path); strings.Contains(raw, "warehouse") {
		t.Fatal("saved deleted profile")
	}
}

func TestSessionSchemaChanges(t *testing.T) {
	cfg, path := sessionFixture(t)
	m, dispatch := startSession(t, cfg)
	typeText(m, "lfblue")
	dispatch(step(m, tea.KeyPressMsg{Code: tea.KeyEnter}))
	m.queryeditor.SetQuery("SELECT 9")
	saveAndRead(t, m, path)
	for _, ddl := range []string{"ALTER TABLE Inventory RENAME COLUMN Kind TO Type", "DROP TABLE Inventory"} {
		if _, err := m.pool.ExecuteQuery(t.Context(), ddl); err != nil {
			t.Fatal(err)
		}
		next, drive := configuredApp(t, cfg, "")
		drive(step(next, controlKey('y')))
		if next.pool == nil || next.queryeditor.SQL() != "SELECT 9" || next.tableview.TableName() != "" ||
			next.restoreTable != nil || !strings.Contains(next.statusbar.View(), "unavailable") {
			t.Fatal("stale table or filter applied")
		}
	}
}

func TestSessionNoOptInOrExplicitTarget(t *testing.T) {
	cfg, path := sessionFixture(t)
	m, _ := startSession(t, cfg)
	before := saveAndRead(t, m, path)
	for _, dsn := range []string{"", db.DemoDSN, cfg.Connections[0].DSN()} {
		one := NewWithDSN(cfg, dsn)
		if one.dialog != nil || one.sessionPath != "" || saveAndRead(t, &one, path) != before {
			t.Fatal("explicit target touched session")
		}
		one.Close()
	}
	skip := New(cfg)
	defer skip.Close()
	step(&skip, tea.KeyPressMsg{Code: tea.KeyEscape})
	if !skip.connmanager.Active() || skip.dsn != "" || saveAndRead(t, &skip, path) != before {
		t.Fatal("skipping restore opened a connection or overwrote the snapshot")
	}
	cfg.Session.Enabled = false
	disabled := New(cfg)
	defer disabled.Close()
	if disabled.dialog != nil || disabled.sessionPath != "" || saveAndRead(t, &disabled, path) != before {
		t.Fatal("disabled sessions accessed storage")
	}
}

func TestSessionKeyringAndRouteIdentity(t *testing.T) {
	cfg, path := sessionFixture(t)
	keyring.MockInit()
	t.Cleanup(keyring.MockRestore)
	if err := cfg.AddKeyring("secret-store", true, cfg.Connections[0].DSN()); err != nil {
		t.Fatal(err)
	}
	m, dispatch := configuredApp(t, cfg, "")
	m.connmanager.SetActive(false)
	dispatch(step(m, connmanager.ConnectionSelectedMsg{Conn: *cfg.ActiveConnection()}))
	raw := saveAndRead(t, m, path)
	if strings.Contains(raw, "private-target") || strings.Contains(raw, cfg.ActiveConnection().Keyring) {
		t.Fatal("stored keyring credentials")
	}
	next, drive := configuredApp(t, cfg, "")
	keyring.MockInit() // key removed after the review was shown
	drive(step(next, controlKey('y')))
	if next.dsn != "" || !next.connmanager.Active() {
		t.Fatal("used stale keyring data")
	}
	const dsn = "postgres://test:password@db.invalid/fixture"
	a := sessionTarget("profile", dsn, &sshtunnel.Config{User: "u", Host: "jump.invalid"})
	if a == sessionTarget("profile", dsn, nil) || a == sessionTarget("profile", dsn, &sshtunnel.Config{User: "u", Host: "elsewhere.invalid"}) {
		t.Fatal("SSH route not bound to target")
	}
}

func TestSessionTabLimitKeepsActive(t *testing.T) {
	cfg, path := sessionFixture(t)
	m, _ := startSession(t, cfg)
	for i := 0; i < maxSessionTabs+1; i++ {
		m.openConnection(m.dsn, m.ssh)
	}
	m.queryeditor.SetQuery("SELECT 'active'")
	saveAndRead(t, m, path)
	s, err := readSession(path, time.Now())
	if err != nil || len(s.Tabs) != maxSessionTabs || s.Tabs[s.Current].Draft != "SELECT 'active'" {
		t.Fatal("lost active tab or exceeded limit")
	}
}
