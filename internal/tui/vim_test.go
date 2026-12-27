package tui

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/tui/components/sidebar"
	"github.com/lealencar/lazydb/internal/tui/components/tableview"
)

func TestVimOptInAndTableViews(t *testing.T) {
	m, _ := demoApp(t)
	m.relatedPreview = false
	for _, k := range "2341" {
		typeText(m, string(k))
		if m.tableview.ActiveTab() != int(k-'1') || m.motion.source != nil {
			t.Fatal("default view shortcuts changed")
		}
	}
	typeText(m, "?")
	if !m.showHelp {
		t.Fatal("default help binding changed")
	}
	step(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	toggle := func() {
		step(m, controlKey('k'))
		typeText(m, "vim navigation")
		step(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	}
	toggle()
	if !m.vimEnabled || m.cfg.VimNavigation || !strings.Contains(ansi.Strip(m.shortHelp()), "alt+1–4") {
		t.Fatal("palette must toggle Vim for this run only")
	}
	typeText(m, "2j3l")
	if b := m.tableview.Bookmark(); b.Row != 2 || b.Column != 3 || m.tableview.ActiveTab() != tableview.TabData {
		t.Fatal("count switched views or moved to the wrong cell")
	}
	typeText(m, strings.Repeat("9", 80))
	if m.motion.count != maxMotionCount || !strings.Contains(ansi.Strip(m.shortHelp()), "9999") {
		t.Fatal("count overflowed or disappeared from the footer")
	}
	typeText(m, "k")
	if m.tableview.Bookmark().Row != 0 || m.motionHelp() != "" {
		t.Fatal("count was not consumed")
	}
	for _, k := range "2314" {
		step(m, tea.KeyPressMsg{Code: k, Mod: tea.ModAlt})
		if m.tableview.ActiveTab() != int(k-'1') {
			t.Fatalf("Alt+%c did not switch views", k)
		}
	}
	typeText(m, "1") // Links is a tree
	typeText(m, "3")
	step(m, tea.KeyPressMsg{Code: tea.KeyF1})
	help := ansi.Strip(strings.Join(m.helpLines(), "\n"))
	for _, hint := range []string{"Vim grids", "first/last column", "repeat/reverse", "alt+1–4", "ctrl+n/p"} {
		if !m.showHelp || !strings.Contains(help, hint) || m.motion.source != nil {
			t.Fatalf("missing %q or stale prefix in help\n%s", hint, help)
		}
	}
	step(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	toggle()
	typeText(m, "2")
	if m.vimEnabled || m.tableview.ActiveTab() != tableview.TabStructure {
		t.Fatal("toggle did not restore unprefixed table shortcuts")
	}
	typeText(m, "/cust")
	if !m.sidebar.Filtering() {
		t.Fatal("default Explorer find was lost")
	}
}

func TestVimDirectionalSearchAndPaging(t *testing.T) {
	m, dispatch := configuredApp(t, &config.Config{VimNavigation: true}, db.DemoDSN)
	m.relatedPreview = false
	enter := tea.KeyPressMsg{Code: tea.KeyEnter}
	check := func(row int) {
		t.Helper()
		if b := m.tableview.Bookmark(); b.Row != row || b.Column != 3 || b.Page != 0 || m.motionHelp() != "" {
			t.Fatalf("unexpected selection after search %+v, hint %q", b, m.motionHelp())
		}
	}
	typeText(m, "2/PAID")
	step(m, enter)
	check(1)
	typeText(m, "2n")
	check(5)
	typeText(m, "N")
	check(3)
	typeText(m, "?paid")
	step(m, enter)
	check(1)
	typeText(m, "n")
	check(0)
	typeText(m, "n")
	check(5)
	typeText(m, "/cancel")
	step(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	typeText(m, "N")
	check(0)
	typeText(m, "n")
	check(5)
	typeText(m, "/missing")
	step(m, enter)
	if !strings.Contains(m.motionHelp(), "No match") || m.tableview.Bookmark().Row != 5 {
		t.Fatal("miss changed the selection or lacked feedback")
	}

	// Simulate a stale lookahead. The next real page will be empty.
	m.tableview.ColumnGrid().Data.Truncated = true
	m.tableview.SetTotalRows(0)
	for _, key := range "9999jnN" {
		if cmd := step(m, tea.KeyPressMsg{Code: key}); cmd != nil {
			t.Fatalf("local navigation %q requested more rows", key)
		}
	}
	if !strings.Contains(checkFrame(t, m, 80, 24), "ctrl+n next") {
		t.Fatal("stale next-page shortcut")
	}
	typeText(m, "4")
	page := step(m, controlKey('n'))
	if page == nil || m.motion.count != 0 {
		t.Fatal("expected one next page request")
	}
	typeText(m, "2/partial")
	dispatch(page)
	if g := m.columnGrid(); g == nil || len(g.Data.Rows) != 0 || m.motion.source != nil || m.tableview.CurrentPage() != 1 {
		t.Fatal("new page inherited search")
	}
	typeText(m, "0ln")
	if !strings.Contains(m.motionHelp(), "No previous search") || m.tableview.Bookmark().Column != 1 {
		t.Fatal("empty page inherited matches or lost header navigation")
	}
	page = step(m, controlKey('p'))
	if page == nil || page().(tabMsg).msg.(tableview.RequestPageMsg).Page != 0 {
		t.Fatal("previous page unavailable")
	}
}

func TestVimFocusIsolation(t *testing.T) {
	m, _ := configuredApp(t, &config.Config{VimNavigation: true}, db.DemoDSN)
	m.relatedPreview = false
	const text = "23j0$?/nN"
	esc, enter := tea.KeyPressMsg{Code: tea.KeyEscape}, tea.KeyPressMsg{Code: tea.KeyEnter}
	typeText(m, "2f"+text)
	if m.filter == nil || m.filter.input.Value() != text || m.motion.source != nil {
		t.Fatal("filter input leaked to the grid")
	}
	step(m, esc)
	typeText(m, "3")
	step(m, tea.KeyPressMsg{Code: tea.KeyF7})
	typeText(m, text)
	if m.columns == nil || m.columns.filter != text || m.motion.source != nil {
		t.Fatal("column search leaked to the grid")
	}
	step(m, esc)
	typeText(m, "2/")
	step(m, controlKey('k'))
	typeText(m, text)
	if m.picker == nil || m.picker.filter != text || m.motion.source != nil {
		t.Fatal("palette input leaked to a pending search")
	}
	step(m, esc)
	typeText(m, "3")
	step(m, enter)
	typeText(m, "9$0")
	if g, _ := m.tableview.Record(); !g.Detail() || m.motion.source != nil || m.tableview.Bookmark().Column != 0 {
		t.Fatal("detail accepted grid motions")
	}
	step(m, enter)
	typeText(m, "4")
	step(m, tea.MouseWheelMsg{X: m.leftWidth() + 2, Y: 3, Button: tea.MouseWheelDown})
	typeText(m, "j")
	if m.tableview.Bookmark().Row != 2 {
		t.Fatal("count survived a mouse action")
	}
	typeText(m, "4")
	step(m, controlKey('b'))
	typeText(m, "h/"+text)
	if !m.sidebar.Filtering() || m.activePanel != panelSidebar || m.motion.source != nil {
		t.Fatal("Explorer filter inherited grid state")
	}
}

func TestVimSearchFollowsOnlyTheCurrentResult(t *testing.T) {
	m, dispatch := configuredApp(t, &config.Config{VimNavigation: true}, db.DemoDSN)
	typeText(m, ":")
	const query = "SELECT 'first' AS value UNION ALL SELECT '京都'"
	next := step(m, startSQL(t, m, query)())
	step(m, controlKey('o'))
	typeText(m, "/京都")
	dispatch(next)
	step(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if g := m.columnGrid(); g == nil || m.motion.last != "京都" || m.queryeditor.SQL() != query {
		t.Fatal("a later batch discarded the pending search or changed SQL")
	} else if value, _ := g.Selected(); value != "京都" {
		t.Fatal("newly loaded rows were not searchable")
	}
	typeText(m, "3?first")
	step(m, tea.KeyPressMsg{Code: tea.KeyF8})
	if m.motion.source != nil || !m.queryeditor.Browsing() || m.queryeditor.ResultSQL() != db.DemoQuery {
		t.Fatal("previous result inherited a pending search")
	}
	typeText(m, "2")
	step(m, tea.KeyPressMsg{Code: tea.KeyF9})
	if m.motion.source != nil || m.queryeditor.ResultSQL() != query {
		t.Fatal("next result inherited a count")
	}
}

func TestVimCustomActionsAndSingleEdit(t *testing.T) {
	file := filepath.Join(t.TempDir(), "motions.db")
	conn, err := sql.Open("sqlite", file)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(t.Context(), `
		CREATE TABLE items(id INTEGER PRIMARY KEY, name TEXT);
		INSERT INTO items VALUES (1, 'old'), (2, 'keep');
		CREATE TABLE writes(id INTEGER);
		CREATE TRIGGER count_changes AFTER UPDATE ON items BEGIN INSERT INTO writes VALUES (new.id); END;
	`); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{VimNavigation: true, Keybindings: map[string]string{"pin": "5", "find": "!", "edit": "/", "filter": "$", "preview": "N"}}
	if err := cfg.ValidatePreferences(); err != nil {
		t.Fatal(err)
	}
	m, dispatch := configuredApp(t, cfg, config.SQLiteDSN(file))
	m.relatedPreview = false
	dispatch(step(m, sidebar.TableSelectedMsg{Schema: "main", Table: "items"}))
	typeText(m, "25")
	if m.tableview.Bookmark().Pin != "id" || m.motion.count != 0 {
		t.Fatal("custom binding was consumed as a digit or repeated")
	}
	step(m, tea.KeyPressMsg{Code: '$', Mod: tea.ModAlt})
	step(m, tea.KeyPressMsg{Code: '/', Mod: tea.ModAlt})
	typeText(m, "old")
	step(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.dialog != nil || m.filter != nil || m.tableview.Bookmark().Column != 1 || m.motion.last != "old" {
		t.Fatal("shadowed motions inaccessible via Alt")
	}
	typeText(m, "9N")
	if m.dialog == nil || m.dialog.title != "Table SQL" || m.motion.source != nil {
		t.Fatal("custom preview lost precedence")
	}
	step(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	const value = "34j?$nN/"
	typeText(m, "9999/"+value)
	if m.dialog == nil || m.dialog.mode != valueDialog || m.dialog.input.Value() != value {
		t.Fatal("custom edit or modal text was consumed as navigation")
	}
	step(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	typeText(m, "33nN")
	if m.dialog == nil || m.dialog.mode != commitDialog || m.motion.source != nil {
		t.Fatal("grid keys escaped the confirmation")
	}
	dispatch(step(m, controlKey('y')))
	r, err := m.pool.ReadQuery(t.Context(), "SELECT name, (SELECT count(*) FROM writes) FROM items ORDER BY id", 2)
	if err != nil || len(r.Rows) != 2 || r.Rows[0][0] != value || r.Rows[1][0] != "keep" || r.Rows[0][1] != "1" {
		t.Fatalf("expected exactly one explicitly confirmed update, got %+v, %v", r, err)
	}
}
