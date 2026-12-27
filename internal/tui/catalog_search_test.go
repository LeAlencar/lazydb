package tui

import (
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"strings"
	"testing"
)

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
