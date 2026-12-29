package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/lealencar/lazydb/internal/reporttemplate"
)

func chooseTemplateEdit(t *testing.T, m *Model, drive func(tea.Cmd), name string) {
	t.Helper()
	key := bookmarkKeys(m, drive)
	key(controlKey('k'), "template")
	if entries := m.matches(); len(entries) == 0 || entries[0].action != "report-editor" {
		t.Fatal("missing report template action")
	}
	key(tea.KeyEnter)
	if view := checkFrame(t, m, 80, 24); !strings.Contains(view, "New from SQL draft") || strings.Contains(ansi.Strip(m.switcherView("")), "private-source") {
		t.Fatal(view)
	}
	key(name, tea.KeyEnter)
	if m.picker != nil || m.dialog == nil || m.dialog.template == nil || m.dialog.mode != templateDialog {
		t.Fatal("missing offline editor", m.View().Content)
	}
}

func TestReportTemplateEditorCreateAndDiscover(t *testing.T) {
	m, drive, file := reportApp(t, "SELECT 'private-source'")
	key := bookmarkKeys(m, drive)
	const draft = "SELECT id FROM orders WHERE id >= "
	const markers = "{{first:int}} AND status = {{state:text}} AND id >= {{first:int}}"
	key(":")
	m.queryeditor.SetQuery(draft)
	before := m.queryeditor.Results()
	chooseTemplateEdit(t, m, drive, "")
	key("../bad", controlKey('p'))
	if view := checkFrame(t, m, 80, 24); !strings.Contains(view, "1–64") || m.dialog.mode != templateDialog {
		t.Fatal(view)
	}
	key(controlKey('u'), "orders")
	if view := checkFrame(t, m, 80, 24); !strings.Contains(view, "already exists") {
		t.Fatal("missing live duplicate warning", view)
	}
	key(controlKey('p'), controlKey('y'), controlKey('u'), "sample", tea.KeyTab, "{{first:oops}}")
	if view := checkFrame(t, m, 80, 24); !strings.Contains(view, "expected {{name:type}}") {
		t.Fatal("missing live marker error", view)
	}
	key(controlKey('p'), controlKey('y'), tea.KeyF5, tea.KeyF6)
	if m.dialog.mode != templateDialog || m.dialog.template.Draft().SQL != draft+"{{first:oops}}" {
		t.Fatal("invalid source advanced to review or ran")
	}
	key(controlKey('g'), tea.PasteMsg{Content: draft + markers})
	if view := checkFrame(t, m, 80, 24); !strings.Contains(view, "Valid · 2 parameters") {
		t.Fatal(view)
	}
	key(controlKey('p'))
	view := checkFrame(t, m, 100, 32)
	for _, want := range []string{"Create template?", "reports/sample.sql", "Required parameters (2)", "first (int)", "state (text)", "SELECT id", "{{first:int}}", "^Y create"} {
		if !strings.Contains(view, want) {
			t.Fatalf("missing %s\n%s", want, view)
		}
	}
	key(tea.KeyEnter, tea.KeyF5, tea.PasteMsg{Content: "ctrl+y"})
	copy := filepath.Join(filepath.Dir(file), "sample.sql")
	noReportFiles(t, copy)
	key(tea.KeyTab, " ORDER BY id", controlKey('y'))
	noReportFiles(t, copy)
	key(controlKey('p'))
	save := step(m, controlKey('y'))
	if save == nil {
		t.Fatal("save should run off the UI thread")
	}
	noReportFiles(t, copy)
	drive(save)
	const want = draft + markers + " ORDER BY id"
	if raw, err := os.ReadFile(copy); err != nil || string(raw) != want {
		t.Fatal("wrong saved source", err, string(raw))
	}
	if m.dialog != nil || m.queryeditor.SQL() != draft || m.queryeditor.Results() != before || m.hasRunningSQL() || !m.dirty() {
		t.Fatal("save modified the active buffer or ran SQL")
	}
	key(controlKey('k'), "reports", tea.KeyEnter, "sample", tea.KeyEnter)
	if m.dialog == nil || m.dialog.report == nil || m.dialog.report.stage != editingReport || m.dialog.report.template.Source() != want {
		t.Fatal("saved report picker did not load the new definition")
	}
	key(tea.PasteMsg{Content: "101"}, tea.KeyTab, tea.PasteMsg{Content: "private-parameter"}, tea.KeyEscape)
	chooseTemplateEdit(t, m, drive, "sample")
	if m.dialog.template.Draft().SQL != want || strings.Contains(m.View().Content, "private-parameter") {
		t.Fatal("bound inputs entered the template")
	}
	key(tea.KeyEscape, "!")
	if m.queryeditor.SQL() != draft+"!" || m.activePanel != panelQuery || m.queryeditor.Results() != before {
		t.Fatal("lost focus, caret or results")
	}
	if entries, err := m.queries.Search(""); err != nil || len(entries) != 0 {
		t.Fatal("wrote SQL to history", err)
	}
}

func TestReportTemplateEditorReplacementAndStaleSave(t *testing.T) {
	const original = "SELECT {{n:int}} AS id"
	m, drive, file := reportApp(t, original)
	key := bookmarkKeys(m, drive)
	m.production = true
	chooseTemplateEdit(t, m, drive, "orders")
	key(", {{n:text}}", controlKey('p'))
	if view := checkFrame(t, m, 80, 24); !strings.Contains(view, "conflicting types") || m.dialog.mode != templateDialog {
		t.Fatal(view)
	}
	const replacement = "SELECT {{day:date}}, {{m:month}}, {{flag:bool}}"
	key(controlKey('g'), tea.PasteMsg{Content: replacement}, controlKey('p'))
	if view := checkFrame(t, m, 90, 30); !strings.Contains(view, "Replace template?") || !strings.Contains(view, "^Y replace") || !strings.Contains(view, "flag (bool)") {
		t.Fatal(view)
	}
	key(tea.KeyEnter, tea.KeyF5, tea.PasteMsg{Content: "y"})
	if data, err := os.ReadFile(file); err != nil || string(data) != original {
		t.Fatal("unconfirmed replacement", err)
	}
	save := step(m, controlKey('y'))
	if err := os.WriteFile(file, []byte("SELECT 'newer'"), 0600); err != nil {
		t.Fatal(err)
	}
	drive(save)
	if view := checkFrame(t, m, 80, 24); !strings.Contains(view, "changed") || m.dialog.template.Draft().SQL != replacement {
		t.Fatal("stale edit lost", view)
	}
	key(tea.KeyTab, controlKey('u'), "recovered", controlKey('p'), controlKey('y'))
	if loaded, err := reporttemplate.Load("recovered"); err != nil || loaded.Source() != replacement {
		t.Fatal("recovery failed", err)
	}
	if loaded, err := reporttemplate.Load("orders"); err != nil || loaded.Source() != "SELECT 'newer'" {
		t.Fatal("lost concurrent update", err)
	}
	chooseTemplateEdit(t, m, drive, "orders")
	key(" AS label", controlKey('p'), controlKey('y'))
	pickReport(t, m, drive)
	if m.dialog.report.template.Source() != "SELECT 'newer' AS label" {
		t.Fatal("picker did not see edited definition")
	}
}

func TestReportTemplateEditorCancelledWork(t *testing.T) {
	m, drive, file := reportApp(t, "SELECT 42")
	key := bookmarkKeys(m, drive)
	key(controlKey('k'), "template", tea.KeyEnter, "orders")
	load := step(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	key(tea.KeyEscape)
	drive(load)
	if m.dialog != nil {
		t.Fatal("late load reopened the editor")
	}
	chooseTemplateEdit(t, m, drive, "orders")
	key(" AS n", controlKey('p'))
	save := step(m, controlKey('y'))
	key(tea.KeyEscape)
	drive(save)
	if m.dialog == nil || m.dialog.mode != templateDialog || m.dialog.template.Draft().SQL != "SELECT 42 AS n" {
		t.Fatal("cancelled save dropped the edit")
	}
	key(tea.KeyEscape)
	if raw, err := os.ReadFile(file); err != nil || string(raw) != "SELECT 42" || m.dialog != nil {
		t.Fatal("cancelled save changed disk", err)
	}
}

func TestReportTemplateEditorOfflineAndExactInput(t *testing.T) {
	const sql = "SELECT 'one'\r\n-- saved\r\n"
	m, drive, file := reportApp(t, sql)
	pool := m.pool
	m.pool = nil
	defer func() { m.pool = pool }()
	key := bookmarkKeys(m, drive)
	chooseTemplateEdit(t, m, drive, "orders")
	key(controlKey('g'))
	for _, text := range []string{"SELECT '\x1b[31m'", "SELECT 1\t", strings.Repeat("\n", 10000), strings.Repeat("a", reporttemplate.MaxBytes+1)} {
		key(tea.PasteMsg{Content: text}, controlKey('p'))
		if m.dialog.mode != templateDialog || m.dialog.template.Draft().SQL != sql {
			t.Fatal("a lossy paste replaced the selection")
		}
	}
	key(tea.PasteMsg{Content: "SELECT '東京'\n-- new\n"}, tea.KeyF5, controlKey('p'), controlKey('y'))
	if raw, err := os.ReadFile(file); err != nil || string(raw) != "SELECT '東京'\r\n-- new\r\n" {
		t.Fatal("lost line endings or required connection", err)
	}
}
