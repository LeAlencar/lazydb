package tui

import (
	tea "charm.land/bubbletea/v2"
	"github.com/lealencar/lazydb/internal/db"
	"strings"
	"testing"
)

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

func TestProductionStatement(t *testing.T) {
	m, dispatch := demoApp(t)
	m.production = true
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
}
