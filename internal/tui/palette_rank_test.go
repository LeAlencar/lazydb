package tui

import (
	"slices"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/tui/components/sidebar"
)

func TestPaletteRankActiveTabAndMouse(t *testing.T) {
	m := scaleModel(t)
	m.addWorkspace("second")
	m.mouseEnabled = true
	m.pool = unicodeTab{} // No database reads implemented.
	m.focus(panelMain)
	m.tableview.SetLoading("sales", "東京")
	m.tableview.SetData(&db.QueryResult{Columns: []string{"id"}, Rows: [][]string{{"42"}}})
	idle := func(msg tea.Msg) {
		t.Helper()
		if step(m, msg) != nil || m.current != 1 || m.activePanel != panelMain {
			t.Fatal("ranking scheduled work or changed the active workspace")
		}
	}
	idle(controlKey('k'))
	for _, clear := range []tea.Msg{controlKey('u'), tea.KeyPressMsg{Code: tea.KeyBackspace}} {
		idle(tea.PasteMsg{Content: "x"})
		idle(clear)
		rows := m.matches()
		if m.picker.row != 1 || rows[0].tab != 0 || rows[1].action != "tab" || rows[1].tab != 1 {
			t.Fatal("clearing the filter lost the active tab or changed tab order")
		}
	}
	idle(tea.MouseWheelMsg{Button: tea.MouseWheelDown})
	for _, size := range [][2]int{{108, 16}, {32, 12}} {
		idle(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		checkFrame(t, m, size[0], size[1])
		if e := m.matches()[m.picker.row]; e.action != "record" || m.palettePreview(e).target != "sales.東京" {
			t.Fatal("resize moved the selected record action or its preview")
		}
	}
	l := m.switcherSize(len(m.matches()))
	idle(tea.MouseClickMsg{Button: tea.MouseLeft, X: (m.width-l.width)/2 + 5, Y: (m.height-l.height)/2 + 3 + m.picker.row - l.first})
	if m.picker != nil || !m.activeGrid().Detail() {
		t.Fatal("click missed the ranked action in the scrolled list")
	}
	idle(controlKey('k'))
	idle(tea.KeyPressMsg{Code: tea.KeyDown})
	if m.matches()[m.picker.row].action != "record-field" {
		t.Fatal("record view did not prioritize field search")
	}
}

func TestPaletteRankExactAndStable(t *testing.T) {
	m := scaleModel(t)
	m.pool = unicodeTab{}
	m.focus(panelQuery)
	m.queryeditor.SetQuery("SELECT 'private'")
	m.sidebar.SetSchemas([]sidebar.SchemaEntry{{Name: "sales", Tables: []db.TableInfo{
		{Name: "reports"}, {Name: "東京"}, {Name: "東京_archive"},
	}}})
	step(m, controlKey('k'))
	for _, tc := range []struct{ term, action string }{
		{"REPORTS", "reports"}, {"sales.東京", "table"}, {"Save SQL file", "buffer-save"},
		{"sql", "sql"}, {"save sql", "buffer-save-as"}, {"private", ""},
	} {
		step(m, controlKey('u'))
		step(m, tea.PasteMsg{Content: tc.term})
		rows := m.matches()
		if tc.action == "" {
			if len(rows) != 0 || step(m, tea.KeyPressMsg{Code: tea.KeyEnter}) != nil || m.picker == nil {
				t.Fatal("matched a SQL payload or accepted an empty result")
			}
		} else if len(rows) == 0 || rows[0].action != tc.action {
			t.Errorf("expected %q first for %q", tc.action, tc.term)
		}
	}

	// New commands need no scoring rule to remain discoverable. Tied
	// scores retain the order in which the commands were registered.
	p := &switcher{filter: "inspect"}
	p.add(paletteEntry{action: "future-b", title: "Inspect B"})
	p.add(paletteEntry{action: "future-a", title: "Inspect A"})
	m.rankCommands(p.source)
	if hits := p.filtered(); len(hits) != 2 || hits[0].action != "future-b" || hits[1].action != "future-a" {
		t.Fatal("tied actions changed order")
	}
}

func TestPaletteRankAvailability(t *testing.T) {
	m := scaleModel(t)
	m.queryeditor.SetQuery("SELECT 1")
	check := func(first string, unavailable ...string) {
		t.Helper()
		step(m, controlKey('k'))
		rows := m.matches()
		if got := rows[len(m.tabs)].action; got != first {
			t.Errorf("first command = %s, want %s", got, first)
		}
		for _, e := range rows {
			if slices.Contains(unavailable, e.action) {
				t.Errorf("offered unavailable %s", e.action)
			}
		}
		step(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	}
	check("connect", "complete", "format", "statement", "plan")
	m.pool = clickHouseTab{}
	check("catalog", "edit", "plan", "relationships")
	m.focus(panelMain)
	m.tableview.SetLoading("sales", "orders")
	m.tableview.SetData(&db.QueryResult{Columns: []string{"id"}})
	check("columns", "edit", "record", "json", "match", "children", "follow")
	m.focus(panelQuery)
	m.queryeditor.BeginRead()
	check("complete", "format", "statement", "results", "result-sql")
}

func TestPaletteRankKeepsSelectionOnCompletion(t *testing.T) {
	m, drive := plainApp(t, &config.Config{}, db.DemoDSN)
	typeText(m, ":")
	run := startSQL(t, m, "SELECT 42")
	step(m, controlKey('k'))
	typeText(m, "export")
	step(m, tea.KeyPressMsg{Code: tea.KeyDown})
	before := m.matches()[m.picker.row]
	if before.action != "page" || before.value != "json" {
		t.Fatal("incomplete results outranked the loaded page")
	}
	drive(run)
	rows := m.matches()
	if rows[0].action != "results" || rows[m.picker.row].title != before.title {
		t.Fatal("a completed result should become available without retargeting Enter")
	}
	drive(step(m, tea.KeyPressMsg{Code: tea.KeyEnter}))
	if m.dialog == nil || m.dialog.mode != exportDialog || m.dialog.export.page != 1 || m.dialog.export.format != "json" {
		t.Fatal("Enter did not open the selected table export for review")
	}
}

func TestPaletteRankLostMatchCannotRunSQL(t *testing.T) {
	m := scaleModel(t)
	m.pool = unicodeTab{}
	m.focus(panelQuery)
	m.queryeditor.SetQuery("SELECT 1")
	m.sidebar.SetSchemas([]sidebar.SchemaEntry{{Name: "sales", Tables: []db.TableInfo{{Name: "run selection"}}}})
	step(m, controlKey('k'))
	typeText(m, "run selection")
	rows := m.matches()
	if len(rows) < 2 || rows[0].action != "table" || rows[1].action != "statement" {
		t.Fatal("expected a catalog match ahead of the SQL run action")
	}
	m.sidebar.SetSchemas(nil)
	m.invalidateCommands()
	if step(m, tea.KeyPressMsg{Code: tea.KeyEnter}) != nil || m.queryeditor.Running() || m.dialog != nil {
		t.Fatal("catalog refresh retargeted Enter to the run action")
	}
}
