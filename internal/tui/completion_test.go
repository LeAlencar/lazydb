package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestEditorCompletesOnItsOwnWorkspace(t *testing.T) {
	m, dispatch := demoApp(t)
	typeText(m, ":")
	m.queryeditor.SetQuery("SELECT * FROM orders o JOIN cu")
	previous := m.queryeditor.Results()
	pending := step(m, tea.KeyPressMsg{Code: tea.KeyF2})
	if !m.queryeditor.Completing() || pending == nil {
		t.Fatal("no request")
	}
	origin := m.workspace
	step(m, controlKey('b'))
	typeText(m, "c")
	m.queryeditor.SetQuery("SELECT 'other'")
	dispatch(pending)
	if m.workspace == origin || m.queryeditor.Completing() || m.queryeditor.SQL() != "SELECT 'other'" {
		t.Fatal("suggestions leaked into new tab")
	}
	step(m, controlKey('b'))
	typeText(m, "p")
	if !m.queryeditor.Completing() || !strings.Contains(ansi.Strip(m.View().Content), "customers") {
		t.Fatal(ansi.Strip(m.View().Content))
	}
	dispatch(step(m, tea.KeyPressMsg{Code: tea.KeyTab}))
	if m.activePanel != panelQuery || m.queryeditor.Completing() || m.queryeditor.Results() != previous || m.queryeditor.SQL() != `SELECT * FROM orders o JOIN "main"."customers" ON o."customer_id" = "customers"."customer_id"` {
		t.Fatal(m.queryeditor.SQL())
	}
	m.queryeditor.SetQuery("SELECT * FROM ")
	stale := step(m, tea.KeyPressMsg{Code: tea.KeySpace, Mod: tea.ModCtrl})
	if !m.queryeditor.Completing() {
		t.Fatal("Ctrl+Space did not open suggestions")
	}
	dispatch(step(m, tea.KeyPressMsg{Code: tea.KeyEscape}))
	dispatch(stale)
	if m.activePanel != panelQuery || m.queryeditor.Completing() || m.queryeditor.SQL() != "SELECT * FROM " {
		t.Fatal("escape closed editor or stale menu reopened")
	}
}

func TestPaletteInsertsSnippetWithoutExecution(t *testing.T) {
	m, dispatch := demoApp(t)
	m.cfg.Snippets = map[string]string{"customer lookup": "name,\n  city"}
	typeText(m, ":")
	m.queryeditor.SetQuery("SELECT  FROM customers")
	previous := m.queryeditor.Results()
	for range len(" FROM customers") {
		step(m, tea.KeyPressMsg{Code: tea.KeyLeft})
	}
	request := step(m, tea.KeyPressMsg{Code: tea.KeyF2})
	step(m, controlKey('k'))
	typeText(m, "customer lookup")
	dispatch(step(m, tea.KeyPressMsg{Code: tea.KeyEscape}))
	if m.queryeditor.SQL() != "SELECT  FROM customers" {
		t.Fatal("palette cancellation changed SQL")
	}
	step(m, controlKey('k'))
	typeText(m, "customer lookup")
	dispatch(step(m, tea.KeyPressMsg{Code: tea.KeyEnter}))
	dispatch(request)
	if m.queryeditor.Completing() || m.activePanel != panelQuery || m.queryeditor.Results() != previous || m.queryeditor.SQL() != "SELECT name,\n  city FROM customers" {
		t.Fatal(m.queryeditor.SQL())
	}
}
