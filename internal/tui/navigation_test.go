package tui

import (
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"reflect"
	"strings"
	"testing"
)

func TestChildNavigationAndTrail(t *testing.T) {
	m, dispatch := demoApp(t)
	press := func(key rune) { dispatch(step(m, tea.KeyPressMsg{Code: key})) }
	press('P')
	press('j')
	press('l')
	original := m.tableview.Bookmark()
	press('o')
	if m.tableview.TableName() != "customers" || !strings.Contains(ansi.Strip(m.View().Content), "João") {
		t.Fatal("missing parent")
	}
	parent := m.tableview.Bookmark()
	press('O')
	if m.picker == nil || len(m.matches()) != 1 || !strings.Contains(m.matches()[0].title, "orders (customer_id)") {
		t.Fatal("missing child relationship")
	}
	checkFrame(t, m, 32, 12)
	checkFrame(t, m, 90, 26)
	press(tea.KeyEnter)
	g, _ := m.tableview.Record()
	if len(g.Data.Rows) != 2 || g.Data.Rows[0][0] != "102" || g.Data.Rows[1][0] != "107" {
		t.Fatal("child filter", g.Data.Rows)
	}
	bar, _ := m.workspaceBar()
	if !strings.Contains(ansi.Strip(bar), "orders › customers › main.orders") {
		t.Fatal(ansi.Strip(bar))
	}
	press(tea.KeyBackspace)
	if !reflect.DeepEqual(parent, m.tableview.Bookmark()) {
		t.Fatal("lost parent bookmark")
	}
	press('O')
	press(tea.KeyEnter)
	step(m, controlKey('b'))
	press(tea.KeyBackspace)
	if m.picker == nil || len(m.matches()) != 2 {
		t.Fatal("missing traversal history")
	}
	press(tea.KeyDown)
	press(tea.KeyEnter)
	if len(m.back) != 0 || !reflect.DeepEqual(original, m.tableview.Bookmark()) {
		t.Fatal("lost original bookmark")
	}
	press('O')
	if m.picker == nil || len(m.matches()) != 0 || !strings.Contains(m.picker.note, "No visible") {
		t.Fatal("expected empty incoming list")
	}
}
