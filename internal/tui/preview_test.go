package tui

import (
	"reflect"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestPreviewSQLDoesNotChangeDraftOrView(t *testing.T) {
	m, dispatch := demoApp(t)
	m.queryeditor.SetQuery("SELECT 'draft'")
	press := func(code rune) { dispatch(step(m, tea.KeyPressMsg{Code: code})) }
	typeText(m, "lllf")
	press(tea.KeyTab)
	typeText(m, "aid")
	press(tea.KeyEnter)
	press('h')
	press('s')
	press('s')
	press('j')
	before := m.tableview.Bookmark()
	m.production = true
	press('V')
	const want = `SELECT *
FROM "main"."orders"
WHERE "status" LIKE ? ESCAPE '!'
ORDER BY "total" DESC, "id"`
	if m.dialog == nil || m.dialog.mode != messageDialog || m.dialog.copyText != want {
		t.Fatalf("unexpected SQL to copy: %+v", m.dialog)
	}
	screen := ansi.Strip(m.View().Content)
	for _, part := range []string{"Table SQL", "Parameters in bind order", `"%aid%"`, "paging omitted", "y copy SQL"} {
		if !strings.Contains(screen, part) {
			t.Fatalf("missing %q in %s", part, screen)
		}
	}
	if step(m, tea.KeyPressMsg{Code: 'y'}) == nil || m.dialog == nil {
		t.Fatal("missing clipboard command")
	}
	for _, width := range []int{32, 43, 78, 120} {
		step(m, tea.WindowSizeMsg{Width: width, Height: 12})
		for _, line := range strings.Split(m.View().Content, "\n") {
			if ansi.StringWidth(line) > width {
				t.Fatalf("preview overflow at %d: %s", width, line)
			}
		}
	}
	press(tea.KeyEscape)
	if m.dialog != nil || m.activePanel != panelMain || m.queryeditor.SQL() != "SELECT 'draft'" || !reflect.DeepEqual(before, m.tableview.Bookmark()) || m.cancelQuery != nil {
		t.Fatal("preview changed the SQL buffer, focus, selection or execution state")
	}
}
