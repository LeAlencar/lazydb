package tui

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/reporttemplate"
	"github.com/lealencar/lazydb/internal/tui/components/grid"
)

func TestReportBuilderDemo(t *testing.T) {
	m, drive, file := reportApp(t, "SELECT 1")
	key := bookmarkKeys(m, drive)
	t.Setenv("REPORT_BUILDER_DEMO", db.DemoDSN)
	if err := json.Unmarshal([]byte(`[{"name":"demo","env":"REPORT_BUILDER_DEMO","production":true,"required_report_masks":{"totals":["status"]}}]`), &m.cfg.Connections); err != nil {
		t.Fatal(err)
	}
	if err := config.Save(m.cfg); err != nil {
		t.Fatal(err)
	}
	m.production, m.profileName = true, "demo"
	key(":")
	m.queryeditor.SetQuery("SELECT 'unfinished'")
	before := m.queryeditor.Results()
	key(controlKey('k'), "builder", tea.KeyEnter, tea.KeyTab)
	if view := checkFrame(t, m, 32, 12); !strings.Contains(view, "select an output") || strings.Contains(view, "unfinished") {
		t.Fatal(view)
	}
	back := tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift}
	key(tea.KeyEnd, tea.KeyRight, tea.KeyUp, tea.KeyRight, tea.KeyRight, tea.KeyRight, tea.KeyTab, tea.KeyHome, tea.KeyRight, tea.KeyRight)
	if view := checkFrame(t, m, 32, 12); !strings.Contains(view, ">= {{p1:int}}") {
		t.Fatal(view)
	}
	key(tea.KeyTab, tea.KeyDown, tea.KeyDown, tea.KeyLeft, tea.KeyTab, tea.KeyF5, controlKey('y'))
	const sql = "SELECT SUM(\"total\") AS \"total\",\n       \"status\"\nFROM \"main\".\"orders\"\nWHERE \"id\" >= {{p1:int}}\nGROUP BY \"status\"\nORDER BY \"total\" DESC"
	if m.dialog.builder.Draft().SQL != sql || m.dialog.template != nil || m.hasRunningSQL() {
		t.Fatal(m.dialog.builder.Draft())
	}
	key(tea.KeyEnd)
	if view := checkFrame(t, m, 32, 12); !strings.Contains(view, "DESC") {
		t.Fatal(view)
	}
	key(back, back, back)
	if view := checkFrame(t, m, 80, 20); !strings.Contains(view, "SUM") || !strings.Contains(view, "value") {
		t.Fatal(view)
	}
	key(tea.KeyTab, tea.KeyTab, tea.KeyTab, tea.KeyEnter, "totals", controlKey('b'), tea.KeyEnter)
	if draft := m.dialog.template.Draft(); draft.Name != "totals" || draft.SQL != sql {
		t.Fatal("backtracking lost selection or name")
	}
	key(controlKey('p'), tea.KeyEnter, tea.KeyF5)
	noReportFiles(t, filepath.Join(filepath.Dir(file), "totals.sql"))
	key(controlKey('y'))
	if loaded, err := reporttemplate.Load("totals"); err != nil || loaded.Source() != sql {
		t.Fatal("missing reviewed template", err)
	}
	if m.activePanel != panelQuery || m.queryeditor.Results() != before || m.hasRunningSQL() {
		t.Fatal("builder changed editor or ran SQL")
	}
	key(controlKey('k'), "reports", tea.KeyEnter, "totals", tea.KeyEnter, "101", controlKey('p'), tea.KeyEnter, tea.KeyF5)
	r := m.dialog.report
	if r.stage != reviewingPreview || !slices.Equal(r.plan.options.Args, []any{int64(101)}) || !strings.Contains(r.plan.sql, `"id" >= ?`) || r.sample.Data != nil {
		t.Fatal("lost production review or typed binding")
	}
	if view := checkFrame(t, m, 96, 32); !strings.Contains(view, "PROD") || !strings.Contains(view, "required: status") || !strings.Contains(view, "SUM") {
		t.Fatal(view)
	}
	key(controlKey('y'))
	if r.stage != reportSample || len(r.sample.Data.Rows) != 3 || r.sample.Data.Rows[0][0] != "451.75" {
		t.Fatal("unexpected sample", m.View().Content)
	}
	key("c")
	if view := checkFrame(t, m, 80, 24); !strings.Contains(view, "total by status · bar chart") || strings.Contains(view, "paid") || !strings.Contains(view, "[REDACTED]") {
		t.Fatal(view)
	}
	key("c", tea.KeyEnd)
	checkFrame(t, m, 32, 12)
	key(tea.KeyHome)
	if view := checkFrame(t, m, 96, 24); !strings.Contains(view, "line chart") || strings.Contains(view, "paid") {
		t.Fatal(view)
	}
	key(tea.KeyEscape, tea.KeyRight, "c")
	if r.chart != nil || strings.Contains(checkFrame(t, m, 80, 24), "c chart") {
		t.Fatal("offered a redacted text measure")
	}
	key(tea.KeyEscape, "!")
	if m.activePanel != panelQuery || m.queryeditor.SQL() != "SELECT 'unfinished'!" || m.queryeditor.Results() != before {
		t.Fatal("lost editor focus")
	}
}

func TestReportBuilderEscapeAndResize(t *testing.T) {
	m, drive, _ := reportApp(t, "SELECT 1")
	key := bookmarkKeys(m, drive)
	m.tableview.SetStructure([]db.ColumnInfo{{Name: "顧客👩‍💻Café", DataType: "TEXT"}})
	origin := m.activePanel
	for i := 0; i < 4; i++ {
		key(controlKey('k'), "builder", tea.KeyEnter, tea.KeyRight)
		for range i {
			key(tea.KeyTab)
		}
		for _, w := range []int{32, 50, 84} {
			view := checkFrame(t, m, w, 12)
			if !strings.Contains(view, "顧客") {
				t.Fatal(view)
			}
		}
		key(tea.WindowSizeMsg{Width: 25, Height: 8}, tea.KeyEnter, tea.KeyEscape)
		if m.dialog != nil || m.activePanel != origin || m.hasRunningSQL() {
			t.Fatal("escape lost focus")
		}
		checkFrame(t, m, 80, 24)
	}
}

func TestReportBuilderIncompatibleChart(t *testing.T) {
	for _, data := range []*db.QueryResult{
		{Columns: []string{"n", "n"}, Numeric: []bool{true, false}, Rows: [][]string{{"1", "a"}}},
		{Columns: []string{"n", "x"}, Numeric: []bool{false, false}, Rows: [][]string{{"1", "a"}}},
		{Columns: []string{"n", "x"}, Numeric: []bool{true, false}, Rows: [][]string{{"bad", "a"}}},
		{Columns: []string{"n", "x"}, Numeric: []bool{true, false}, Rows: [][]string{{"", "a"}}, Nulls: [][]bool{{true, false}}},
		{Columns: []string{"n"}, Numeric: []bool{true}, Rows: [][]string{{"1"}}},
	} {
		r := reportFlow{sample: grid.New(data)}
		if r.sampleChart("line", 0) != nil || r.sampleChart("bar", 0) != nil {
			t.Fatal("accepted incompatible measure or axis")
		}
	}
}
