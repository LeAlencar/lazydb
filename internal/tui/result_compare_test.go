package tui

import (
	"strings"
	"testing"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/render"
)

func comparePress(t *testing.T, m *Model, codes ...rune) {
	t.Helper()
	for _, code := range codes {
		if step(m, tea.KeyPressMsg{Code: code}) != nil {
			t.Fatalf("comparison dispatched work on %q", code)
		}
	}
}

func compareScreen(t *testing.T, m *Model, width, height int, want ...string) string {
	t.Helper()
	screen := checkFrame(t, m, width, height)
	if !utf8.ValidString(screen) {
		t.Fatal("invalid UTF-8")
	}
	for _, s := range want {
		if !strings.Contains(screen, s) {
			t.Fatalf("missing %q at %dx%d\n%s", s, width, height, screen)
		}
	}
	return screen
}

func TestCompareSQLResults(t *testing.T) {
	m, dispatch := demoApp(t)
	typeText(m, ":")
	const before = "SELECT 11 AS id, 'A' AS tenant, NULL AS note, '' AS value UNION ALL SELECT 11,'B','same','old' UNION ALL SELECT 12,'A','gone','x'"
	const after = "SELECT 'old' AS value, 'B' AS tenant, 11 AS id, 'same' AS note UNION ALL SELECT 'y','A',13,'new' UNION ALL SELECT 'NULL','A',11,''"
	for _, sql := range []string{before, after, "SELECT 'unrelated'"} {
		dispatch(startSQL(t, m, sql))
	}

	// Leave a selected SQL fragment and an unrelated record open. Neither
	// result chosen for the comparison is the active grid.
	const selection = "SELECT 'draft'"
	const draft = "SELECT 1; " + selection
	m.queryeditor.SetQuery(draft)
	for range selection {
		step(m, tea.KeyPressMsg{Code: tea.KeyLeft, Mod: tea.ModShift})
	}
	press := func(codes ...rune) { t.Helper(); comparePress(t, m, codes...) }
	press(tea.KeyF8, tea.KeyF8, tea.KeyF8)
	step(m, controlKey('o'))
	press('j', 'l', tea.KeyEnter)
	original, row, col := m.queryeditor.SelectedCell()
	press(tea.KeyF11)
	compareScreen(t, m, 32, 12, "Compare SQL results", "Choose Before", "#2", "#3")
	press('k', 'V')
	compareScreen(t, m, 80, 24, "SQL #2", "SELECT 11")
	press(tea.KeyEscape, tea.KeyEnter, 'k', 'k', tea.KeyEnter)
	compareScreen(t, m, 32, 12, "Choose After", "Choose a different result")
	press(tea.KeyDown, tea.KeyEnter, tea.KeyEnter)
	compareScreen(t, m, 32, 12, "Choose key columns", "Press space to mark a key")
	press(tea.KeySpace, tea.KeyEnter)
	compareScreen(t, m, 80, 24, "before: duplicate key at rows 1 and 2", "[x] #1", "[ ] #2")
	press('j', tea.KeySpace, tea.KeyEnter)
	for _, width := range []int{56, 80, 144} {
		view := compareScreen(t, m, width, 24, "Before #2", "After #3", "~ Changed", "1/3", "# id", "# tenant", "~ note", "~ value")
		for _, want := range []string{`~ note NULL ""`, `~ value "" "NULL"`} {
			if !strings.Contains(strings.Join(strings.Fields(view), " "), want) {
				t.Fatalf("failed to align %s:\n%s", want, view)
			}
		}
	}
	compareScreen(t, m, 32, 12, "~ Changed", "Before  NULL", `After   ""`, "esc close")
	press('j', tea.KeyEnter)
	compareScreen(t, m, 32, 12, `Before  ""`, `After   "NULL"`)
	press(tea.KeyEscape, tea.KeyRight)
	compareScreen(t, m, 32, 12, "- Removed", `Before  "12"`, "After   <missing>")
	press(tea.KeyEnd)
	compareScreen(t, m, 32, 12, "+ Added", "Before  <missing>", `After   "13"`, "3/3")
	press('h', tea.KeyHome, tea.KeyPgDown)
	compareScreen(t, m, 80, 24, "1 changed", "1 removed", "1 added", "1 same", "field 4/4")
	press(tea.KeyBackspace)
	compareScreen(t, m, 80, 24, "[x] #1", "[x] #2")
	press(tea.KeyEnter, tea.KeyF5, tea.KeyF8, tea.KeyF9)
	step(m, tea.PasteMsg{Content: "do not edit"})
	step(m, tea.MouseClickMsg{Button: tea.MouseLeft, X: 1, Y: 2})
	step(m, controlKey('b'))
	press('n', tea.KeyEscape)
	got, r, c := m.queryeditor.SelectedCell()
	if m.comparison != nil || m.dialog != nil || m.prefix || m.activePanel != panelQuery || m.cancelQuery != nil ||
		got != original || r != row || c != col || !m.queryeditor.Browsing() || !m.queryeditor.ColumnGrid().Detail() ||
		!m.demoResults || m.queryeditor.SQL() != draft || m.queryeditor.ResultSQL() != db.DemoQuery {
		t.Fatal("comparison disturbed focus, selected record, result provenance or draft")
	}
	press(tea.KeyEscape)
	m.production = true
	dispatch(step(m, tea.KeyPressMsg{Code: tea.KeyF6}))
	if m.dialog == nil || m.dialog.sql != selection {
		t.Fatal("lost the draft selection")
	}
}

func comparisonApp(t *testing.T, before, after *db.QueryResult) *Model {
	t.Helper()
	m := testApp(t)
	m.reducedMotion = true
	typeText(&m, ":")
	m.queryeditor.AddBatch("first", render.NewGrid(before), false)
	m.queryeditor.AddBatch("second", render.NewGrid(after), false)
	return &m
}

func TestCompareTruncatedSQLResults(t *testing.T) {
	for _, tc := range []struct {
		before, after        bool
		scope, first, second string
	}{
		{true, false, "before truncated", "- Removed", "? After only"},
		{false, true, "after truncated", "+ Added", "? Before only"},
		{true, true, "both truncated", "? Before only", "? After only"},
	} {
		t.Run(tc.scope, func(t *testing.T) {
			result := func(only string, truncated bool) *db.QueryResult {
				return &db.QueryResult{Columns: []string{"id", "note"}, Rows: [][]string{{"1", only}, {only, "text"}}, Truncated: truncated}
			}
			m := comparisonApp(t, result("old", tc.before), result("new", tc.after))
			step(m, controlKey('k'))
			typeText(m, "diff")
			compareScreen(t, m, 80, 24, "Compare SQL results", "F11")
			comparePress(t, m, tea.KeyEnter)
			compareScreen(t, m, 32, 12, "truncated", "Choose Before")
			if tc.before {
				comparePress(t, m, 'V')
				compareScreen(t, m, 32, 12, "SQL #1 · truncated")
				comparePress(t, m, tea.KeyEscape)
			}
			comparePress(t, m, tea.KeyEnter, tea.KeyEnter)
			compareScreen(t, m, 32, 12, "Before #1", "After #2", "Incomplete", tc.scope)
			comparePress(t, m, tea.KeySpace, tea.KeyEnter)
			compareScreen(t, m, 32, 12, "Incomplete", tc.scope, "~ Changed", `Before  "old"`, `After   "new"`)
			// Confirmed removals and additions precede uncertain matches.
			for _, kind := range []string{tc.first, tc.second} {
				comparePress(t, m, 'l')
				marker := "<missing>"
				if strings.HasPrefix(kind, "?") {
					marker = "<unknown>"
				}
				compareScreen(t, m, 32, 12, tc.scope, kind, marker)
				comparePress(t, m, tea.KeyEnter)
				compareScreen(t, m, 32, 12, "Incomplete", marker)
				comparePress(t, m, tea.KeyEscape)
			}
			comparePress(t, m, tea.KeyBackspace, tea.KeyBackspace, tea.KeyBackspace)
			compareScreen(t, m, 32, 12, "Choose Before")
		})
	}
}

func TestCompareInvalidKeysAndLabels(t *testing.T) {
	before := &db.QueryResult{Columns: []string{"id", "v"}}
	for _, tc := range []struct {
		after *db.QueryResult
		want  string
	}{
		{&db.QueryResult{Columns: []string{"id", "v"}, Rows: [][]string{{"private", "1"}, {"private", "2"}}}, "after: duplicate key at rows 1 and 2"},
		{&db.QueryResult{Columns: []string{"id", "id"}}, "after: duplicate column labels at positions 1 and 2"},
		{&db.QueryResult{Columns: []string{"id", "V"}}, "after: missing column at before position 2"},
		{&db.QueryResult{Columns: []string{"id", "v", "other"}}, "after: extra columns"},
	} {
		m := comparisonApp(t, before, tc.after)
		comparePress(t, m, tea.KeyF11, tea.KeyEnter, tea.KeyEnter, tea.KeySpace, tea.KeyEnter)
		screen := checkFrame(t, m, 32, 12)
		if !strings.Contains(strings.Join(strings.Fields(screen), " "), tc.want) || strings.Contains(screen, "private") || m.comparison.diff != nil {
			t.Errorf("expected only %q\n%s", tc.want, screen)
		}
	}
	duplicate := &db.QueryResult{Columns: []string{"id", "id", ""}}
	m := comparisonApp(t, duplicate, before)
	comparePress(t, m, tea.KeyF11, tea.KeyEnter, tea.KeyEnter, tea.KeyEnd, tea.KeySpace, tea.KeyEnter)
	compareScreen(t, m, 32, 12, "Key columns need names")
	comparePress(t, m, tea.KeySpace, 'k', tea.KeySpace, 'k', tea.KeySpace, tea.KeyEnter)
	compareScreen(t, m, 80, 24, "before: duplicate column labels at positions 1 and 2")
}

func TestCompareEmptyAndLongValues(t *testing.T) {
	const name = "東京\x1b[2J\n👩‍💻"
	long := strings.Repeat("東京 Cafe\u0301 ", 50) + "\x1b[2J\nend"
	for _, rows := range [][][]string{nil, {{"1", long}}} {
		before := &db.QueryResult{Columns: []string{"id", name}, Rows: rows, Truncated: true}
		m := comparisonApp(t, before, before)
		comparePress(t, m, tea.KeyF11, tea.KeyEnter, tea.KeyEnter, tea.KeySpace, tea.KeyEnter, tea.KeyEnd, tea.KeyEnter)
		compareScreen(t, m, 32, 12, "No differences in shown rows", "Incomplete")
	}
	m := comparisonApp(t, &db.QueryResult{Columns: []string{"id", name}, Rows: [][]string{{"1", "old"}}},
		&db.QueryResult{Columns: []string{name, "id"}, Rows: [][]string{{long, "1"}}})
	comparePress(t, m, tea.KeyF11, tea.KeyEnter, tea.KeyEnter, tea.KeySpace, tea.KeyEnter)
	for _, width := range []int{32, 55, 56, 68, 144} {
		compareScreen(t, m, width, 12, "東京", "…", "Changed")
	}
	comparePress(t, m, tea.KeyEnter, tea.KeyEnd)
	screen := compareScreen(t, m, 80, 24, `end"`)
	if !strings.Contains(strings.Join(strings.Fields(screen), ""), `\x1b[2J\nend"`) {
		t.Fatal("expanded value lost its escaped suffix", screen)
	}
	if strings.Contains(m.View().Content, "\x1b[2J") {
		t.Fatal("raw terminal controls in the preview")
	}
}

func TestCompareResultsScope(t *testing.T) {
	m, dispatch := demoApp(t)
	typeText(m, ":")
	comparePress(t, m, tea.KeyF11)
	if m.comparison != nil {
		t.Fatal("a single result cannot form a pair")
	}
	dispatch(startSQL(t, m, "SELECT 'private to first tab' AS id"))
	run := startSQL(t, m, "SELECT 'partial' AS id")
	next := step(m, run())
	comparePress(t, m, tea.KeyF11)
	if next == nil || m.comparison != nil || m.queryeditor.ComparisonResults() != nil {
		t.Fatal("offered comparison during a provisional batch")
	}
	dispatch(next)
	origin := m.workspace
	m.addWorkspace("unused")
	typeText(m, ":")
	comparePress(t, m, tea.KeyF11)
	if m.comparison != nil || m.queryeditor.ComparisonResults() != nil || strings.Contains(ansi.Strip(m.View().Content), "private to first tab") {
		t.Fatal("other connection could access the first tab's results")
	}
	m.activate(0)
	comparePress(t, m, tea.KeyF11, tea.KeyEnter, tea.KeyEnter, tea.KeySpace, tea.KeyEnter, tea.KeyEnter)
	if m.comparison == nil || m.dialog == nil {
		t.Fatal("did not open comparison detail")
	}
	step(m, connectionMsg{pool: m.pool})
	if origin.comparison != nil || origin.dialog != nil || origin.queryeditor.ComparisonResults() != nil {
		t.Fatal("reconnection retained comparison values")
	}
}
