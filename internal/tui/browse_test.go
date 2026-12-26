package tui

import (
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/tui/components/queryeditor"
	"github.com/lealencar/lazydb/internal/tui/components/sidebar"
)

func TestFilteredParentRoundTrip(t *testing.T) {
	m, dispatch := demoApp(t)
	press := func(code rune) { dispatch(step(m, tea.KeyPressMsg{Code: code})) }
	m.queryeditor.SetQuery("SELECT 'draft'")
	typeText(m, "Plllfpaid")
	for _, width := range []int{112, 50, 80} {
		step(m, tea.WindowSizeMsg{Width: width, Height: 24})
		hint := ansi.Strip(m.shortHelp())
		if !strings.Contains(hint, "paid") || !strings.Contains(hint, "NULL") || ansi.StringWidth(hint) > width {
			t.Fatalf("filter prompt at %d: %s", width, hint)
		}
	}
	press(tea.KeyEnter)
	press('h')
	press('s')
	press('s')
	press('j')
	before := m.tableview.Bookmark()
	g, _ := m.tableview.Record()
	if before.Pin != "id" || before.Query.Sort != "total" || !before.Query.Desc || before.Column != 2 || before.Row != 1 ||
		len(g.Data.Rows) != 4 || g.Data.Rows[1][0] != "106" || !strings.Contains(ansi.Strip(m.View().Content), "↓ total") {
		t.Fatalf("unexpected sorted selection %+v\n%s", before, ansi.Strip(m.View().Content))
	}
	press('o')
	g, _ = m.tableview.Record()
	screen := ansi.Strip(m.View().Content)
	if len(g.Data.Rows) != 1 || g.Data.Rows[0][0] != "1" || !strings.Contains(screen, "Marina") || strings.Contains(screen, "1 rows") || !strings.Contains(screen, "backspace") {
		t.Fatal(screen)
	}
	press(tea.KeyBackspace)
	if !reflect.DeepEqual(m.tableview.Bookmark(), before) {
		t.Fatalf("lost position or criteria: %+v", m.tableview.Bookmark())
	}
	press(tea.KeyEscape)
	if g, _ := m.tableview.Record(); len(g.Data.Rows) != 7 || m.tableview.Bookmark().Query.Active() {
		t.Fatal("Esc did not reset the query")
	}
	if run := m.queryeditor.Run(); run == nil || run().(queryeditor.ExecuteQueryMsg).Query != "SELECT 'draft'" {
		t.Fatal("lost SQL draft")
	}
}

func TestSecondPageAndBackgroundNavigation(t *testing.T) {
	file := filepath.Join(t.TempDir(), "navigation.db")
	if err := os.WriteFile(file, nil, 0600); err != nil {
		t.Fatal(err)
	}
	dsn := "sqlite:" + (&url.URL{Path: filepath.ToSlash(file)}).EscapedPath()
	conn, err := db.Open(t.Context(), dsn, false)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	for _, sql := range []string{
		"CREATE TABLE parent (id INTEGER PRIMARY KEY)",
		"CREATE TABLE child (id INTEGER PRIMARY KEY, pid INTEGER REFERENCES parent(id), label TEXT)",
		"INSERT INTO parent VALUES (1), (2)",
		"WITH RECURSIVE seq(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM seq WHERE i<410) INSERT INTO child SELECT i, i%2+1, 'same' FROM seq",
	} {
		if _, err := conn.ExecuteQuery(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
	}
	m, dispatch := connectedApp(t, dsn)
	m.relatedPreview = false
	dispatch(step(m, sidebar.TableSelectedMsg{Schema: "main", Table: "child"}))
	press := func(code rune) { dispatch(step(m, tea.KeyPressMsg{Code: code})) }
	typeText(m, "Pl")
	press('=')
	press('l')
	press('s')
	press('n')
	press('j')
	selected := m.tableview.Bookmark()
	g, _ := m.tableview.Record()
	if selected.Page != 1 || selected.Pin != "id" || selected.Row != 1 || selected.Column != 2 ||
		len(g.Data.Rows) != 5 || g.Data.Rows[1][0] != "403" || !strings.Contains(ansi.Strip(m.View().Content), "201–205/205") {
		t.Fatalf("incorrect second page %+v\n%s", selected, ansi.Strip(m.View().Content))
	}
	parent := step(m, tea.KeyPressMsg{Code: 'o'})
	origin := m.workspace
	step(m, controlKey('b'))
	typeText(m, "c")
	dispatch(parent)
	if origin == m.workspace || m.tableview.TableName() != "" || len(m.back) != 0 {
		t.Fatal("background response changed the new tab")
	}
	step(m, controlKey('b'))
	typeText(m, "p")
	g, _ = m.tableview.Record()
	if m.workspace != origin || len(g.Data.Rows) != 1 || g.Data.Rows[0][0] != "2" {
		t.Fatal("wrong parent row in original tab")
	}
	press(tea.KeyBackspace)
	if !reflect.DeepEqual(selected, m.tableview.Bookmark()) {
		t.Fatal("lost page, position or criteria when returning to child")
	}
}

func TestHeaderControlsAndLateResponse(t *testing.T) {
	m, dispatch := demoApp(t)
	click := func(label string, mod tea.KeyMod) {
		t.Helper()
		header := strings.Split(ansi.Strip(m.View().Content), "\n")[2]
		left, _, ok := strings.Cut(header, label)
		if !ok {
			t.Fatal(header)
		}
		dispatch(step(m, tea.MouseClickMsg{X: ansi.StringWidth(left), Y: 2, Button: tea.MouseLeft, Mod: mod}))
	}
	click("total", 0)
	if g, _ := m.tableview.Record(); g.Data.Rows[0][0] != "107" {
		t.Fatal("sort by header")
	}
	click("status", tea.ModShift)
	if m.filter == nil || m.filter.column != "status" {
		t.Fatal("Shift+click must start a filter")
	}
	typeText(m, "q/?:")
	if m.filter.input.Value() != "q/?:" {
		t.Fatal("filter did not own printable keys")
	}
	dispatch(step(m, tea.KeyPressMsg{Code: tea.KeyEscape}))
	stale := step(m, tea.KeyPressMsg{Code: '='})
	dispatch(step(m, tea.KeyPressMsg{Code: tea.KeyEscape}))
	dispatch(stale)
	if g, _ := m.tableview.Record(); len(g.Data.Rows) != 7 || m.tableview.Bookmark().Query.Active() {
		t.Fatal("a stale filter replaced the reset view")
	}
	dispatch(step(m, tea.KeyPressMsg{Code: '='}))
	if g, _ := m.tableview.Record(); len(g.Data.Rows) != 4 {
		t.Fatal("match selected value")
	}
	typeText(m, "f")
	dispatch(step(m, tea.KeyPressMsg{Code: 'n', Mod: tea.ModCtrl}))
	if g, _ := m.tableview.Record(); len(g.Data.Rows) != 0 || !strings.Contains(ansi.Strip(m.View().Content), "status IS NULL") {
		t.Fatal(ansi.Strip(m.View().Content))
	}
	typeText(m, "h")
	if name, _ := m.tableview.Column(); name != "total" {
		t.Fatal("cannot move across empty table")
	}
}

func TestNullRelationshipDoesNotNavigate(t *testing.T) {
	m := testApp(t)
	m.tableview.SetLoading("main", "child")
	m.tableview.SetData(&db.QueryResult{Columns: []string{"a", "b"}, Rows: [][]string{{"1", ""}}, Nulls: [][]bool{{false, true}}})
	m.tableview.SetForeignKeys([]db.ForeignKey{{Schema: "main", Table: "parent", Columns: []string{"a", "b"}, References: []string{"c", "d"}}}, nil)
	if cmd := m.followRecord(); cmd != nil || len(m.back) > 0 || m.currentTable().Table != "child" {
		t.Fatal("followed incomplete composite key")
	}
}

func TestMissingParentDoesNotFallBackToFullTable(t *testing.T) {
	m, dispatch := demoApp(t)
	m.relatedPreview = false
	for _, table := range []string{"customers", "missing"} {
		m.tableview.SetForeignKeys([]db.ForeignKey{{Schema: "main", Table: table, Columns: []string{"id"}, References: []string{"customer_id"}}}, nil)
		dispatch(step(m, tea.KeyPressMsg{Code: 'o'}))
		g, _ := m.tableview.Record()
		if table == "customers" && (g.Data == nil || len(g.Data.Rows) != 0) {
			t.Fatal("missing match should show an empty filtered result")
		}
		if table == "missing" && (g.Data != nil || !strings.Contains(ansi.Strip(m.View().Content), "Error")) {
			t.Fatal("unavailable table should show an error and hide stale rows")
		}
		dispatch(step(m, tea.KeyPressMsg{Code: tea.KeyBackspace}))
		if m.tableview.TableName() != "orders" || m.tableview.Bookmark().Query.Active() {
			t.Fatal("unable to return after missing parent")
		}
	}
}
