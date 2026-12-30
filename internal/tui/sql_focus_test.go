package tui

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/tui/components/queryeditor"
)

func toggleFocusFromPalette(t *testing.T, m *Model) {
	t.Helper()
	before := m.queryeditor.FocusMode()
	if step(m, controlKey('k')) != nil || step(m, tea.PasteMsg{Content: "focus"}) != nil {
		t.Fatal("searching for focus scheduled work")
	}
	entries := m.matches()
	if len(entries) == 0 || entries[0].action != "sql-focus" || m.palettePreview(entries[0]).effect == "" {
		t.Fatal("missing focus toggle or preview")
	}
	if step(m, tea.KeyPressMsg{Code: tea.KeyEnter}) != nil || m.picker != nil || m.animating ||
		m.queryeditor.FocusMode() == before || m.activePanel != panelQuery {
		t.Fatal("toggle scheduled work or lost keyboard focus")
	}
}

func TestSQLFocusLayout(t *testing.T) {
	m, drive := plainApp(t, &config.Config{}, db.DemoDSN)
	key := bookmarkKeys(m, drive)
	key(tea.KeyDown, tea.KeyRight, controlKey('b'), "v")
	m.customWidth, m.customHeight, m.split.fraction = 26, 18, 0.37
	m.production = true
	m.queryeditor.SetQuery(strings.Repeat("-- previous line\n", 42) + "SELECT '東京' AS city")
	data := &db.QueryResult{Columns: []string{"id", "city"}, Truncated: true}
	for i := range 80 {
		data.Rows = append(data.Rows, []string{fmt.Sprint(i), fmt.Sprintf("Cafe\u0301 👩‍💻 %02d", i)})
	}
	m.queryeditor, _ = m.queryeditor.Update(queryeditor.QueryResultMsg{Result: data})
	key(tea.KeyPressMsg{Code: tea.KeyLeft, Mod: tea.ModShift})
	split := m.split
	before := checkFrame(t, m, 144, 44)
	if m.sqlDivider() == 0 || m.inspectorHeight() == 0 || !m.queryeditor.HasSelection() {
		t.Fatal("missing split, inspector or selection")
	}
	m.relatedPreview = true // An eligible relationship, with no preview cached.
	toggleFocusFromPalette(t, m)
	for _, size := range []tea.WindowSizeMsg{{Width: 32, Height: 12}, {Width: 144, Height: 44}} {
		if step(m, size) != nil || m.inspectorHeight() != 0 || m.leftWidth() != 0 || m.sqlDivider() != 0 {
			t.Fatal("hidden panel took space or scheduled a read")
		}
		frame := ansi.Strip(m.View().Content)
		for _, hidden := range []string{"EXPLORER", "customer_id", "GROUP BY", "Cafe", "Results"} {
			if strings.Contains(frame, hidden) {
				t.Fatalf("hidden panel leaked %q\n%s", hidden, frame)
			}
		}
	}
	if step(m, tea.KeyPressMsg{Code: tea.KeyEscape}) != nil || m.preview.data != nil ||
		ansi.Strip(m.View().Content) != before || m.split != split {
		t.Fatal("restoring the split changed the viewport or read the inspector")
	}
	m.relatedPreview = false
	key(controlKey('o'), tea.KeyEnd, tea.KeyUp, tea.KeyRight)
	before = ansi.Strip(m.View().Content)
	toggleFocusFromPalette(t, m)
	checkCues(t, m, panelQuery, "PROD", "Draft 2", "demo / main", "> Results", "truncated", "> city", "Cafe\u0301 👩‍💻 78", "esc exit focus")
	snapshot := func(name string) {
		t.Helper()
		size := tea.WindowSizeMsg{Width: 32, Height: 12}
		checkLayoutSnapshot(t, filepath.Join("testdata", "layout", "32x12-focus-"+name+".golden"), size, m.View().Content)
	}
	snapshot("results")
	key(controlKey('o'))
	checkCues(t, m, panelQuery, "PROD", "> SQL R", "Draft 2", "demo / main", "東京", "truncated", "F6 selection", "esc exit focus")
	snapshot("editor")
	key(controlKey('o'))
	checkFrame(t, m, 144, 44)
	toggleFocusFromPalette(t, m)
	if current, row, col := m.queryeditor.SelectedCell(); current != data || row != 78 || col != 1 ||
		!m.queryeditor.HasSelection() || ansi.Strip(m.View().Content) != before {
		t.Fatal("the draft, selected cell or original scroll changed")
	}
}

func TestSQLFocusProgressAndTabs(t *testing.T) {
	m, drive := plainApp(t, &config.Config{}, db.DemoDSN)
	key := bookmarkKeys(m, drive)
	key(":", controlKey('f'))
	run := startSQL(t, m, "WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<1001) SELECT i, 'row-' || i AS label FROM n")
	toggleFocusFromPalette(t, m)
	checkCues(t, m, panelQuery, "~ Executing query", "ctrl+x cancel", "esc exit focus")
	next := step(m, run())
	checkCues(t, m, panelQuery, "partial", "ctrl+x cancel", "esc exit focus")
	key(controlKey('o'), tea.KeyRight)
	checkCues(t, m, panelQuery, "> Results", "partial", "ctrl+x cancel", "esc exit focus", "row-1")
	original := m.workspace
	m.addWorkspace("other")
	key(":")
	m.queryeditor.SetQuery("SELECT 'untouched'")
	if m.queryeditor.FocusMode() || m.fullQuery {
		t.Fatal("focus mode leaked to another tab")
	}
	toggleFocusFromPalette(t, m)
	drive(next)
	if !original.unread || m.queryeditor.Results() != nil || m.queryeditor.SQL() != "SELECT 'untouched'" {
		t.Fatal("the background result changed the active buffer")
	}
	key(controlKey('b'), "p")
	checkCues(t, m, panelQuery, ">1", "> Results", "truncated", "> label", "esc exit focus")
	checkFrame(t, m, 100, 30)
	key(tea.KeyEscape)
	if !m.fullQuery || m.queryeditor.FocusMode() || !m.queryeditor.Browsing() || m.workspace != original || m.leftWidth() != 0 {
		t.Fatal("Esc lost expanded SQL, result focus or owner")
	}
	key(controlKey('f'), controlKey('b'), "n")
	if !m.queryeditor.FocusMode() || m.queryeditor.Browsing() || m.fullQuery {
		t.Fatal("other tab lost its editor-only layout")
	}
	key(controlKey('b'), "p", controlKey('o'))
	run = startSQL(t, m, "SELECT 'cancel me'")
	toggleFocusFromPalette(t, m)
	next = step(m, run())
	late := next()
	key(controlKey('o'), controlKey('x'))
	if step(m, late) != nil || m.queryeditor.Browsing() || m.cancelQuery != nil || m.queryeditor.Results() != nil {
		t.Fatal("cancel accepted a stale reply")
	}
	checkCues(t, m, panelQuery, "Query cancelled", "esc exit focus")
}

func TestSQLFocusMouseAndTraversal(t *testing.T) {
	m, drive := demoApp(t)
	key := bookmarkKeys(m, drive)
	key("b", ":", controlKey('b'), "v", controlKey('b'), tea.KeyTab)
	checkFrame(t, m, 144, 36)
	left, right := m.sqlPanes()
	if !m.hideExplorer || m.sqlBuffer != left {
		t.Fatal("expected the left pane with a hidden explorer")
	}
	toggleFocusFromPalette(t, m)
	key(tea.MouseWheelMsg{X: 5, Y: 4, Button: tea.MouseWheelDown})
	if m.queryeditor.Browsing() {
		t.Fatal("wheel entered the hidden grid")
	}
	key(controlKey('o'))
	for y, line := range strings.Split(ansi.Strip(m.View().Content), "\n") {
		if before, _, ok := strings.Cut(line, "Porto"); ok {
			key(tea.MouseClickMsg{X: ansi.StringWidth(before), Y: y, Button: tea.MouseLeft})
			break
		}
	}
	data, row := m.queryeditor.SelectedResult()
	if !m.queryeditor.Browsing() || !strings.Contains(data.Rows[row][0], "Porto") || m.sqlBuffer != left {
		t.Fatal("click missed the displayed row or selected a hidden pane")
	}
	key(tea.KeyTab)
	if m.queryeditor.FocusMode() || !m.hideExplorer || m.sqlBuffer != right || m.sqlDivider() == 0 || m.inspectorHeight() != 0 {
		t.Fatal("Tab did not restore the hidden explorer preference and traverse the split")
	}
	toggleFocusFromPalette(t, m)
	key(tea.KeyTab)
	if m.activePanel != panelSidebar || m.queryeditor.FocusMode() || m.leftWidth() == 0 {
		t.Fatal("navigation left the destination hidden")
	}
}
