package tui

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/tui/components/connmanager"
	"github.com/zalando/go-keyring"
)

func TestChildNavigationAndTrail(t *testing.T) {
	m, dispatch := demoApp(t)
	press := func(key rune) { dispatch(step(m, tea.KeyPressMsg{Code: key})) }
	press('P')
	press('j')
	press('l')
	original := m.tableview.Bookmark()
	press('o')
	if m.tableview.TableName() != "customers" || !strings.Contains(ansi.Strip(m.View().Content), "João") {
		t.Fatal("missing parent")
	}
	parent := m.tableview.Bookmark()
	press('O')
	if m.picker == nil || len(m.matches()) != 1 || !strings.Contains(m.matches()[0].title, "orders (customer_id)") {
		t.Fatal("missing child relationship")
	}
	checkFrame(t, m, 32, 12)
	checkFrame(t, m, 90, 26)
	press(tea.KeyEnter)
	g, _ := m.tableview.Record()
	if len(g.Data.Rows) != 2 || g.Data.Rows[0][0] != "102" || g.Data.Rows[1][0] != "107" {
		t.Fatal("child filter", g.Data.Rows)
	}
	bar, _ := m.workspaceBar()
	if !strings.Contains(ansi.Strip(bar), "orders › customers › main.orders") {
		t.Fatal(ansi.Strip(bar))
	}
	press(tea.KeyBackspace)
	if !reflect.DeepEqual(parent, m.tableview.Bookmark()) {
		t.Fatal("lost parent bookmark")
	}
	press('O')
	press(tea.KeyEnter)
	step(m, controlKey('b'))
	press(tea.KeyBackspace)
	if m.picker == nil || len(m.matches()) != 2 {
		t.Fatal("missing traversal history")
	}
	press(tea.KeyDown)
	press(tea.KeyEnter)
	if len(m.back) != 0 || !reflect.DeepEqual(original, m.tableview.Bookmark()) {
		t.Fatal("lost original bookmark")
	}
	press('O')
	if m.picker == nil || len(m.matches()) != 0 || !strings.Contains(m.picker.note, "No visible") {
		t.Fatal("expected empty incoming list")
	}
}

func TestCatalogSearchSelectionAndCancellation(t *testing.T) {
	m, dispatch := demoApp(t)
	open := func(query string) {
		step(m, controlKey('k'))
		dispatch(step(m, tea.PasteMsg{Content: "#" + query}))
		if m.picker == nil || !m.picker.catalog || len(m.matches()) == 0 {
			t.Fatalf("missing %q", query)
		}
		checkFrame(t, m, 32, 12)
		checkFrame(t, m, 100, 28)
		dispatch(step(m, tea.KeyPressMsg{Code: tea.KeyEnter}))
	}
	step(m, controlKey('k'))
	late := step(m, tea.PasteMsg{Content: "#orders"})
	step(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	step(m, controlKey('k'))
	dispatch(late)
	if m.picker == nil || !m.picker.commands() || len(m.matches()) == 0 || m.matches()[0].action != "tab" {
		t.Fatal("late catalog response overwrote next palette")
	}
	step(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	open("city")
	if col, ok := m.tableview.Column(); !ok || col != "city" || m.currentTable().Table != "customers" {
		t.Fatal("column jump", col, m.currentTable())
	}
	open("orders_customer")
	if m.currentTable().Table != "orders" || m.tableview.DataActive() || !strings.Contains(ansi.Strip(m.View().Content), "orders_customer") {
		t.Fatal("index jump", ansi.Strip(m.View().Content))
	}
}

func TestPaletteSavedQuery(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"HOME", "USERPROFILE", "XDG_CONFIG_HOME", "APPDATA"} {
		t.Setenv(name, dir)
	}
	m, dispatch := configuredApp(t, &config.Config{History: true}, db.DemoDSN)
	const query = "SELECT 'Marina' AS customer"
	if err := m.queries.Add(query); err != nil {
		t.Fatal(err)
	}
	step(m, controlKey('k'))
	dispatch(step(m, tea.PasteMsg{Content: "@mrna"}))
	if m.picker == nil || !m.picker.history || len(m.matches()) != 1 {
		t.Fatal("missing saved SQL")
	}
	original := m.queryeditor.Results()
	dispatch(step(m, tea.KeyPressMsg{Code: tea.KeyEnter}))
	if m.queryeditor.SQL() != query || m.queryeditor.Results() != original || m.activePanel != panelQuery {
		t.Fatal("saved SQL should load into the editor without execution")
	}
}

func TestJSONFromGridAndSQL(t *testing.T) {
	m, dispatch := demoApp(t)
	m.tableview.SetData(&db.QueryResult{Columns: []string{"v"}, Rows: [][]string{{"{\"東京\": [12]}"}}})
	typeText(m, "J")
	if m.tree == nil || !strings.Contains(checkFrame(t, m, 80, 24), "東京") {
		t.Fatal("missing JSON inspector")
	}
	step(m, controlKey('k'))
	checkFrame(t, m, 32, 12)
	if m.picker != nil {
		t.Fatal("palette stole JSON focus")
	}
	step(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.tree != nil || m.activePanel != panelMain {
		t.Fatal("table focus")
	}
	checkFrame(t, m, 88, 27)
	typeText(m, ":")
	const sql = "SELECT 'null', NULL, 'bad json'"
	m.queryeditor.SetQuery(sql)
	dispatch(step(m, tea.KeyPressMsg{Code: tea.KeyF5}))
	step(m, controlKey('o'))
	typeText(m, "J")
	if m.tree == nil {
		t.Fatal("JSON null rejected")
	}
	step(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	typeText(m, "lJ")
	if m.dialog == nil || !strings.Contains(m.dialog.lines[0], "SQL NULL") {
		t.Fatal("ambiguous SQL NULL")
	}
	step(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	typeText(m, "lJ")
	if m.dialog == nil || m.tree != nil || !m.queryeditor.Browsing() || m.queryeditor.SQL() != sql {
		t.Fatal("invalid JSON changed draft or focus")
	}
}

func TestKeyringProductionStatementAndUnavailableProfile(t *testing.T) {
	dir := t.TempDir()
	for _, key := range []string{"XDG_CONFIG_HOME", "HOME", "USERPROFILE", "APPDATA"} {
		t.Setenv(key, dir)
	}
	keyring.MockInit()
	t.Cleanup(keyring.MockRestore)
	path := filepath.Join(dir, "client.db")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{ActiveConnIndex: -1}
	if err := cfg.AddKeyring("client", true, config.SQLiteDSN(path)); err != nil {
		t.Fatal(err)
	}
	m, dispatch := configuredApp(t, cfg, "")
	if !m.production || !m.keyring || m.pool == nil {
		t.Fatal("missing keyring connection or production guard")
	}
	typeText(m, ":")
	const draft = "SELECT 'x;y'; SELECT 2"
	m.queryeditor.SetQuery(draft)
	dispatch(step(m, tea.KeyPressMsg{Code: tea.KeyF6}))
	if m.dialog == nil || m.dialog.sql != "SELECT 2" || m.dialog.mode != runDialog {
		t.Fatalf("missing approval for current statement: %+v", m.dialog)
	}
	dispatch(step(m, controlKey('y')))
	if r := m.queryeditor.Results(); r == nil || len(r.Rows) != 1 || r.Rows[0][0] != "2" || m.queryeditor.SQL() != draft {
		t.Fatal("statement or draft changed")
	}
	profile := cfg.Connections[0]
	step(m, controlKey('b'))
	dispatch(step(m, tea.KeyPressMsg{Code: 'c'}))
	if !m.production || !m.keyring || len(m.tabs) != 2 {
		t.Fatal("duplicate should inherit guard")
	}
	keyring.MockInit()
	dispatch(step(m, connmanager.ConnectionSelectedMsg{Conn: profile}))
	if !m.connmanager.Active() || len(m.tabs) != 2 {
		t.Fatal("failed credential lookup should not open a tab")
	}
	n := New(cfg)
	defer n.Close()
	if !n.connmanager.Active() || n.dsn != "" {
		t.Fatal("unavailable keyring should open connections")
	}
}
