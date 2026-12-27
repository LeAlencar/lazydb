package tui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/render"
)

func sparklineCommand(t *testing.T, m *Model) {
	t.Helper()
	step(m, controlKey('k'))
	typeText(m, "sparkline")
	if entries := m.matches(); len(entries) != 1 || entries[0].action != "sparkline" {
		t.Fatalf("missing palette command: %v", entries)
	}
	step(m, tea.KeyPressMsg{Code: tea.KeyEnter})
}

func TestSparklinePartialCopyAndExport(t *testing.T) {
	m, dispatch := demoApp(t)
	typeText(m, ":")
	const stmt = "SELECT seq, reading FROM measurements ORDER BY seq"
	m.queryeditor.SetQuery(stmt)
	d := &db.QueryResult{
		Columns: []string{"seq", "reading"}, Numeric: []bool{true, true},
		Rows:  [][]string{{"1", "-1.200"}, {"2", ""}, {"3", "2.3"}},
		Nulls: [][]bool{nil, {false, true}, nil},
	}
	m.queryeditor.AddBatch(stmt, render.NewGrid(d), true)
	step(m, controlKey('o'))
	typeText(m, "l")
	sparklineCommand(t, m)
	step(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if view := checkFrame(t, m, 80, 24); !strings.Contains(view, "reading by seq asc  rows 1-3 partial") || !strings.Contains(view, "[▁]-█") {
		t.Fatal(view)
	}
	if m.queryeditor.Results() != nil || m.activePanel != panelQuery {
		t.Fatal("partial result became exportable or lost focus")
	}
	batch := &db.QueryResult{Columns: d.Columns, Numeric: d.Numeric, Truncated: true}
	m.queryeditor.AddBatch(stmt, render.NewGrid(batch), false)
	if view := ansi.Strip(m.View().Content); !strings.Contains(view, "rows 1-3 truncated") || strings.Contains(view, "partial") {
		t.Fatal(view)
	}
	g := m.columnGrid()
	if value, ok := g.Selected(); !ok || value != "-1.200" || step(m, tea.KeyPressMsg{Code: 'y'}) == nil {
		t.Fatalf("wrong clipboard source %q", value)
	}
	if m.queryeditor.Results() != d || m.queryeditor.SQL() != stmt {
		t.Fatal("chart replaced export source or SQL draft")
	}
	path := filepath.Join(t.TempDir(), "readings.json")
	m.startExport("results", "json")
	step(m, tea.PasteMsg{Content: path})
	dispatch(step(m, tea.KeyPressMsg{Code: tea.KeyEnter}))
	dispatch(step(m, controlKey('y')))
	body, err := os.ReadFile(path)
	var got struct{ Rows [][]any }
	if err != nil || json.Unmarshal(body, &got) != nil || len(got.Rows) != 3 || got.Rows[0][1] != "-1.200" || got.Rows[1][1] != nil {
		t.Fatalf("changed export %s, %v", body, err)
	}
	step(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	m.queryeditor.AddBatch(stmt, render.NewGrid(batch), false)
	step(m, controlKey('o'))
	if g := m.columnGrid(); g == nil || g.Sparkline != nil {
		t.Fatal("chart leaked to a new result")
	}
}

func TestSparklineVisibleChoices(t *testing.T) {
	m, _ := demoApp(t)
	m.relatedPreview = false
	typeText(m, "lll")
	sparklineCommand(t, m)
	if m.dialog == nil || !strings.Contains(ansi.Strip(m.View().Content), "numeric") {
		t.Fatal("text column offered as a measure")
	}
	step(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	typeText(m, "h")
	g := m.columnGrid()
	g.Arrange([]render.Column{{Index: 2}, {Index: 0, Hidden: true}, {Index: 1}, {Index: 3, Hidden: true}})
	sparklineCommand(t, m)
	if choices := m.matches(); len(choices) != 1 || choices[0].title != "customer_id" || choices[0].detail != "#2" {
		t.Fatalf("hidden column in order choices: %v", choices)
	}
	m.tableview.SetLoading("main", "orders")
	step(m, tea.KeyPressMsg{Code: tea.KeyDown})
	if m.picker != nil {
		t.Fatal("stale order picker survived replacement")
	}
}

func TestSparklineBinaryGapAndPaging(t *testing.T) {
	m, dispatch := demoApp(t)
	typeText(m, ":")
	dispatch(startSQL(t, m, "SELECT id, CASE WHEN id = 102 THEN CAST('9999' AS BLOB) ELSE total END AS amount FROM orders ORDER BY id"))
	step(m, controlKey('o'))
	typeText(m, "l")
	sparklineCommand(t, m)
	step(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	g := m.columnGrid()
	if view := checkFrame(t, m, 80, 24); !g.Data.IsBinary(1, 1) || !strings.Contains(view, "[█]-▁") || strings.Contains(view, "max 9999") {
		t.Fatal(view)
	}
	step(m, tea.KeyPressMsg{Code: tea.KeyPgDown})
	if row, col := g.Cursor(); row != 3 || col != 1 {
		t.Fatalf("page skipped a visible row or changed column: %d/%d", row, col)
	}
}
