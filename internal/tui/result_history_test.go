package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/lealencar/lazydb/internal/db"
)

func TestSwitchSQLResults(t *testing.T) {
	m, dispatch := demoApp(t)
	typeText(m, ":")
	const stmt = "SELECT name, city FROM customers\nORDER BY customer_id LIMIT 2;"
	const draft = "SELECT 'unrelated';\n" + stmt
	m.queryeditor.SetQuery(draft)
	m.production = true
	dispatch(step(m, tea.KeyPressMsg{Code: tea.KeyF6}))
	if m.dialog == nil || m.dialog.sql != stmt {
		t.Fatal("approval did not isolate the current statement")
	}
	dispatch(step(m, controlKey('y')))
	first := m.queryeditor.Results()
	step(m, controlKey('o'))
	typeText(m, "jl")
	step(m, tea.KeyPressMsg{Code: tea.KeyEscape})

	// Edit the draft after sending the SQL and before receiving its rows.
	m.production = false
	const other = "SELECT 'fresh' AS label"
	run := startSQL(t, m, other)
	m.queryeditor.SetQuery(draft)
	dispatch(run)
	second := m.queryeditor.Results()
	if second == nil || m.queryeditor.ResultSQL() != other || m.queryeditor.SQL() != draft {
		t.Fatal("result provenance followed edits to the draft")
	}
	step(m, controlKey('o'))
	move := func(code rune) {
		t.Helper()
		if step(m, tea.KeyPressMsg{Code: code}) != nil || m.cancelQuery != nil || m.dialog != nil ||
			m.activePanel != panelQuery || !m.queryeditor.Browsing() || m.queryeditor.SQL() != draft {
			t.Fatal("navigation changed the draft, focus or execution state")
		}
	}
	move(tea.KeyF8)
	if data, row, col := m.queryeditor.SelectedCell(); data != first || row != 1 || col != 1 || data.Rows[row][col] != "Belém" || m.demoResults {
		t.Fatal("wrong selection or demo behavior on the restored grid")
	}
	for _, size := range [][2]int{{32, 12}, {80, 24}, {144, 44}} {
		screen := checkFrame(t, m, size[0], size[1])
		if !strings.Contains(screen, "Results 2/3") || !strings.Contains(screen, "F8/F9") {
			t.Fatal(screen)
		}
	}
	typeText(m, "V")
	if m.dialog == nil || m.dialog.copyText != stmt || m.dialog.title != "Result SQL" || step(m, tea.KeyPressMsg{Code: 'y'}) == nil {
		t.Fatal("missing preview or copy of the submitted statement")
	}
	step(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if step(m, tea.KeyPressMsg{Code: 'y'}) == nil {
		t.Fatal("missing cell copy command")
	}
	dispatch(m.startExport("results", "json"))
	if m.dialog == nil || m.dialog.data != first {
		t.Fatal("export did not select the restored grid")
	}
	path := filepath.Join(t.TempDir(), "result.json")
	dispatch(step(m, tea.PasteMsg{Content: path}))
	dispatch(step(m, tea.KeyPressMsg{Code: tea.KeyEnter}))
	dispatch(step(m, controlKey('y')))
	data, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(data), "Belém") || strings.Contains(string(data), "fresh") {
		t.Fatalf("wrong export: %s, %v", data, err)
	}
	step(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	move(tea.KeyF8)
	if !m.demoResults || m.queryeditor.ResultSQL() != db.DemoQuery {
		t.Fatal("lost demo actions on return to the original result")
	}
	move(tea.KeyF9)
	move(tea.KeyF9)
	if data, row, col := m.queryeditor.SelectedCell(); data != second || row != 0 || col != 0 || m.demoResults {
		t.Fatal("newer result inherited selection or demo actions")
	}
	step(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	step(m, controlKey('k'))
	typeText(m, "Show SQL for current result")
	dispatch(step(m, tea.KeyPressMsg{Code: tea.KeyEnter}))
	if m.dialog == nil || m.dialog.copyText != other || m.queryeditor.SQL() != draft || m.cancelQuery != nil {
		t.Fatal("palette preview did not preserve the draft and execution scope")
	}
}

func TestResultHistoryAfterInterruptedRun(t *testing.T) {
	m, dispatch := demoApp(t)
	typeText(m, ":")
	dispatch(startSQL(t, m, "SELECT 'good'"))
	good := m.queryeditor.Results()
	for _, cancel := range []bool{true, false} {
		run := startSQL(t, m, "SELECT 1 UNION ALL SELECT abs(-9223372036854775808)")
		next := step(m, run())
		partial, _ := m.queryeditor.SelectedResult()
		step(m, tea.KeyPressMsg{Code: tea.KeyF8})
		if data, _ := m.queryeditor.SelectedResult(); data != partial || data == nil || m.queryeditor.Results() != nil || m.queryeditor.ResultSQL() != "" {
			t.Fatal("stepped into history or offered a partial result as complete")
		}
		reply := next()
		want := "Error: Query failed"
		if cancel {
			step(m, controlKey('x'))
			want = "Query cancelled"
		}
		step(m, reply)
		step(m, tea.KeyPressMsg{Code: tea.KeyF9})
		view := ansi.Strip(m.queryeditor.View())
		if m.queryeditor.Results() != nil || m.statusbar.Failed() == cancel || !strings.Contains(view, want) || !strings.Contains(view, "F8 last result") {
			t.Fatalf("unexpected outcome after cancel=%t\n%s", cancel, view)
		}
		step(m, tea.KeyPressMsg{Code: tea.KeyF8})
		if m.queryeditor.Results() != good || m.statusbar.Failed() || m.queryeditor.Browsing() || strings.Contains(ansi.Strip(m.queryeditor.View()), want) {
			t.Fatal("failed execution replaced the previous successful result or left a stale error")
		}
	}
}

func TestResultHistoryStaysInOriginatingTab(t *testing.T) {
	m, dispatch := demoApp(t)
	typeText(m, ":")
	origin := m.workspace
	run := startSQL(t, m, "SELECT 'origin'")
	step(m, controlKey('b'))
	dispatch(step(m, tea.KeyPressMsg{Code: 'c'}))
	dispatch(run)
	typeText(m, ":")
	step(m, tea.KeyPressMsg{Code: tea.KeyF8})
	if m.workspace == origin || m.queryeditor.ResultSQL() != db.DemoQuery || m.queryeditor.CanSwitchResults() {
		t.Fatal("second tab received results from the same connection")
	}
	m.activate(0)
	if m.queryeditor.ResultSQL() != "SELECT 'origin'" || !m.queryeditor.CanSwitchResults() {
		t.Fatal("background completion did not enter its own history")
	}
	m.closeCurrent()
	if origin.queryeditor.Results() != nil || origin.queryeditor.MoveResult(-1) || m.queryeditor.ResultSQL() != db.DemoQuery {
		t.Fatal("close retained results or affected another workspace")
	}
}

func TestReconnectingDropsDelayedSQL(t *testing.T) {
	m, _ := demoApp(t)
	typeText(m, ":")
	const sql = "SELECT 'previous connection'"
	next := step(m, startSQL(t, m, sql)())
	delayed := next()
	// Simulate a fresh connection with the same display label. Ignore
	// the new schema load to inspect the state before demo initialization.
	step(m, connectionMsg{pool: m.pool})
	step(m, delayed)
	step(m, tea.KeyPressMsg{Code: tea.KeyF8})
	if m.cancelQuery != nil || m.demoResults || m.queryeditor.Results() != nil || m.queryeditor.CanSwitchResults() || m.queryeditor.SQL() != sql {
		t.Fatal("a delayed reply repopulated results after reconnection")
	}
}
