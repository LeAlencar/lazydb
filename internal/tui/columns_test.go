package tui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/tui/components/sidebar"
)

func TestColumnPickerTableActions(t *testing.T) {
	file := filepath.Join(t.TempDir(), "columns.db")
	if err := os.WriteFile(file, nil, 0600); err != nil {
		t.Fatal(err)
	}
	dsn := config.Connection{Driver: "sqlite", Database: file}.DSN()
	pool, err := db.Open(t.Context(), dsn, false)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	for _, sql := range []string{
		"CREATE TABLE parent (id INTEGER PRIMARY KEY)",
		"CREATE TABLE child (id INTEGER PRIMARY KEY, pid INTEGER REFERENCES parent(id), payload BLOB, label TEXT)",
		"INSERT INTO parent VALUES (7)",
		"WITH RECURSIVE seq(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM seq WHERE i<203) INSERT INTO child SELECT i, 7, x'01', '東京' || char(10) || 'raw' FROM seq",
	} {
		if _, err := pool.ExecuteQuery(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
	}
	m, dispatch := connectedApp(t, dsn)
	m.relatedPreview = false
	dispatch(step(m, sidebar.TableSelectedMsg{Schema: "main", Table: "child"}))
	press := func(code rune) { dispatch(step(m, tea.KeyPressMsg{Code: code})) }
	press('l')
	press('P')
	press(tea.KeyF7)
	press(tea.KeyUp)
	press(tea.KeySpace) // hidden primary key
	typeText(m, "lbl")
	step(m, controlKey(tea.KeyLeft))
	press(tea.KeyEnter)
	g, _ := m.tableview.Record()
	if got, _ := g.Selected(); got != "東京\nraw" || g.ColumnCount() != 3 || g.ColumnPosition(3) != 0 || g.ColumnPosition(0) != -1 {
		t.Fatalf("picked wrong raw value or order %q %v", got, g.ColumnOrder())
	}
	press('e')
	if m.dialog == nil || m.dialog.mode != valueDialog || m.dialog.data != g.Data || m.dialog.col != 3 || !strings.Contains(m.dialog.lines[2], `id = "1"`) {
		t.Fatal("edit must target the source column and the hidden key")
	}
	press(tea.KeyEscape)
	press('l')
	press('e')
	if m.dialog == nil || m.dialog.title != "Read-only cell" {
		t.Fatal("projection lost binary protection")
	}
	press(tea.KeyEscape)
	clickHeader := func(mod tea.KeyMod) {
		t.Helper()
		header := strings.Split(ansi.Strip(m.View().Content), "\n")[2]
		left, _, found := strings.Cut(header, "label")
		if !found || !strings.Contains(left, "◆ pid") {
			t.Fatal(header)
		}
		dispatch(step(m, tea.MouseClickMsg{X: ansi.StringWidth(left), Y: 2, Button: tea.MouseLeft, Mod: mod}))
	}
	clickHeader(tea.ModShift)
	if m.filter == nil || m.filter.column != "label" {
		t.Fatal("shift-click filtered another field")
	}
	press(tea.KeyEscape)
	clickHeader(0)
	press('=')
	press('n')
	press('j')
	before := m.tableview.Bookmark()
	if before.Column != 3 || before.Page != 1 || before.Row != 1 || before.Pin != "pid" || before.Query.Sort != "label" || len(before.Query.Filters) != 1 || before.Query.Filters[0].Value != "東京\nraw" {
		t.Fatalf("lost a criterion or source coordinate: %+v", before)
	}
	press('o')
	if m.tableview.TableName() != "parent" || m.columnGrid().Projection() != nil {
		t.Fatal("layout leaked to parent or hidden key broke lookup")
	}
	press(tea.KeyBackspace)
	if !reflect.DeepEqual(m.tableview.Bookmark(), before) || m.columnGrid().ColumnPosition(3) != 0 {
		t.Fatal("navigation lost the layout")
	}
	m.startExport("page", "json")
	if m.dialog == nil || !strings.Contains(checkFrame(t, m, 32, 12), "Visible · 1 hidden") || !slices.Equal(m.dialog.data.Columns, []string{"id", "pid", "payload", "label"}) || m.dialog.data.Rows[1][0] != "202" {
		t.Fatal("export source is missing hidden fields")
	}
	press(tea.KeyEscape)
	if !m.tableview.FocusColumn("id") || m.columnGrid().ColumnPosition(0) != 1 || m.tableview.Bookmark().Column != 0 {
		t.Fatal("catalog jump failed to reveal a hidden field")
	}
}

func TestColumnPickerPartialSQLAndDuplicates(t *testing.T) {
	m, dispatch := demoApp(t)
	typeText(m, ":")
	press := func(code rune) { dispatch(step(m, tea.KeyPressMsg{Code: code})) }
	const stmt = "WITH RECURSIVE seq(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM seq WHERE i<300) SELECT i AS dup, NULL AS empty, '東京' || i AS dup FROM seq"
	run := startSQL(t, m, stmt)
	next := step(m, run())
	step(m, controlKey('o'))
	press(tea.KeyF7)
	typeText(m, "dup")
	press(tea.KeyDown)
	if m.columns == nil || m.columns.count() != 2 || !strings.Contains(checkFrame(t, m, 32, 12), "#3") {
		t.Fatal("duplicate labels must be independently addressable")
	}
	press(tea.KeyLeft)
	press(tea.KeyUp)
	press(tea.KeySpace)
	press(tea.KeyDown)
	press(tea.KeyEnter)
	first, _, col := m.queryeditor.SelectedCell()
	if col != 2 || first == nil || m.queryeditor.Results() != nil || m.columnGrid().ColumnCount() != 2 {
		t.Fatal("incorrect partial selection or premature export")
	}
	press(tea.KeyF7)
	for next != nil {
		next = step(m, next())
	}
	if m.columns == nil || m.columns.source != first || m.columns.row != 1 {
		t.Fatal("incoming batches reset the draft")
	}
	press(tea.KeyEscape)
	press('G')
	g := m.columnGrid()
	if raw, ok := g.Selected(); !ok || raw != "東京300" || g.Data != first || m.queryeditor.Results() != first || m.queryeditor.SQL() != stmt {
		t.Fatal("lost the source result, selection or SQL")
	}
	press('l')
	if _, row, col := m.queryeditor.SelectedCell(); col != 1 || !first.IsNull(row, col) {
		t.Fatal("NULL indicator did not follow original ordinal")
	}
	// Click the final displayed row after scrolling; result headers are duplicates.
	for y, line := range strings.Split(ansi.Strip(m.View().Content), "\n") {
		if before, _, ok := strings.Cut(line, "東京300"); ok {
			step(m, tea.MouseClickMsg{Button: tea.MouseLeft, X: ansi.StringWidth(before) + 1, Y: y})
			break
		}
	}
	if _, row, col := m.queryeditor.SelectedCell(); col != 2 || row != 299 {
		t.Fatal("clicked wrong projected SQL cell")
	}
	m.startExport("results", "json")
	if screen := checkFrame(t, m, 32, 12); !strings.Contains(screen, "Visible · 1 hidden") {
		t.Fatal(screen)
	}
	press(tea.KeyF3)
	if screen := checkFrame(t, m, 32, 12); !strings.Contains(screen, "All incl. 1 hidden") {
		t.Fatal(screen)
	}
	path := filepath.Join(t.TempDir(), "all.json")
	step(m, tea.PasteMsg{Content: path})
	press(tea.KeyEnter)
	dispatch(step(m, controlKey('y')))
	content, err := os.ReadFile(path)
	var result struct {
		Columns []string
		Rows    [][]any
	}
	if err != nil || json.Unmarshal(content, &result) != nil || !slices.Equal(result.Columns, []string{"dup", "empty", "dup"}) || len(result.Rows) != 300 || !slices.Equal(result.Rows[299], []any{"300", nil, "東京300"}) {
		t.Fatal("export lost duplicate headers, NULLs or original column order", err)
	}
	press(tea.KeyEscape)
	press(tea.KeyEscape)
	dispatch(startSQL(t, m, "SELECT 1 AS a, 2 AS b WHERE 0"))
	step(m, controlKey('o'))
	press(tea.KeyF7)
	if m.columns == nil || m.columnGrid().Projection() != nil {
		t.Fatal("new empty result inherited the previous layout or could not be browsed")
	}
	press(tea.KeyEnd)
	press(tea.KeyEnter)
	if _, _, col := m.queryeditor.SelectedCell(); col != 1 {
		t.Fatal("empty SQL result lost its selected header")
	}
}

func TestColumnPickerCancelPartialQuery(t *testing.T) {
	m, _ := demoApp(t)
	typeText(m, ":")
	next := step(m, startSQL(t, m, "SELECT 1 AS one, 2 AS two")())
	step(m, controlKey('o'))
	step(m, tea.KeyPressMsg{Code: tea.KeyF7})
	typeText(m, "one")
	step(m, controlKey('x'))
	step(m, next())
	if m.columns != nil || m.queryeditor.Browsing() || m.queryeditor.Results() != nil || m.cancelQuery != nil {
		t.Fatal("query cancellation left a stale draft")
	}
}

func TestColumnPickerMouseAndReset(t *testing.T) {
	m, _ := demoApp(t)
	m.relatedPreview = false
	press := func(code rune) { step(m, tea.KeyPressMsg{Code: code}) }
	press('j')
	press('P')
	press(tea.KeyF7)
	press(tea.KeySpace) // suspend the pin
	press(tea.KeyDown)
	press(tea.KeySpace)
	press(tea.KeyDown)
	press(tea.KeySpace)
	press(tea.KeyDown)
	press(tea.KeySpace)
	if screen := checkFrame(t, m, 32, 12); !strings.Contains(screen, "Keep one column visible") {
		t.Fatal(screen)
	}
	press(tea.KeyUp)
	press(tea.KeyEnter)
	if g := m.columnGrid(); g.ColumnCount() != 1 || m.tableview.Bookmark().Column != 3 || strings.Contains(ansi.Strip(g.View(31, 6)), "◆") {
		t.Fatal("hiding the active column failed to select the next visible column")
	}
	press(tea.KeyF7)
	step(m, controlKey('r'))
	step(m, tea.MouseClickMsg{Button: tea.MouseLeft, X: 0, Y: 0})
	if m.columns != nil || m.columnGrid().ColumnCount() != 1 || m.activePanel != panelMain {
		t.Fatal("outside click applied reset or reached the workspace")
	}
	press(tea.KeyF7)
	step(m, tea.MouseWheelMsg{Button: tea.MouseWheelUp})
	if m.columns.row != 2 {
		t.Fatal("wheel did not move picker focus")
	}
	click := func(label string) {
		t.Helper()
		for y, line := range strings.Split(ansi.Strip(m.View().Content), "\n") {
			if before, _, ok := strings.Cut(line, label); ok {
				step(m, tea.MouseClickMsg{Button: tea.MouseLeft, X: ansi.StringWidth(before), Y: y})
				return
			}
		}
		t.Fatalf("no %q in picker", label)
	}
	press(tea.KeyHome)
	click("[ ] id")
	click("◆ #1")
	if before := m.tableview.Bookmark(); m.columns != nil || before.Row != 1 || before.Column != 0 || before.Pin != "id" || m.columnGrid().ColumnCount() != 2 {
		t.Fatal("mouse selection lost the row, column or pin")
	}
	press(tea.KeyF7)
	step(m, controlKey('r'))
	press(tea.KeyEnter)
	if m.columnGrid().Projection() != nil || m.tableview.Bookmark().Pin != "id" || m.columnGrid().ColumnCount() != 4 {
		t.Fatal("reset should restore the original columns and preserve the pin")
	}
}

func TestColumnPickerDraftBelongsToItsTab(t *testing.T) {
	m, _ := demoApp(t)
	step(m, tea.KeyPressMsg{Code: tea.KeyF7})
	typeText(m, "stat")
	draft := m.columns
	if draft == nil || draft.count() != 1 {
		t.Fatal("expected a single column match")
	}
	m.addWorkspace("other")
	if m.columns != nil {
		t.Fatal("a new tab inherited another tab's column draft")
	}
	m.activate(0)
	if m.columns != draft || m.columns.filter != "stat" {
		t.Fatal("the original tab lost its column search")
	}
	step(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if _, col := m.columnGrid().Cursor(); col != 3 {
		t.Fatal("the draft was not applied to its source grid")
	}
}
