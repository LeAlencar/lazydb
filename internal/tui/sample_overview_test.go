package tui

import (
	"strings"
	"testing"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/render"
)

func overviewCommand(t *testing.T, m *Model, term string) {
	t.Helper()
	step(m, controlKey('k'))
	typeText(m, term)
	if hits := m.matches(); len(hits) == 0 || hits[0].action != "sample-overview" {
		t.Fatalf("missing sample overview for %q", term)
	}
	overviewPress(t, m, tea.KeyEnter)
	if m.picker != nil || m.dialog == nil || m.dialog.profile == nil || m.dialog.profile.overview == nil {
		t.Fatal("overview did not open")
	}
}

func overviewPress(t *testing.T, m *Model, key rune) {
	t.Helper()
	if step(m, tea.KeyPressMsg{Code: key}) != nil {
		t.Fatal("sample navigation scheduled work")
	}
}

func TestSampleOverviewSQL(t *testing.T) {
	m, dispatch := demoApp(t)
	typeText(m, ":")
	dispatch(startSQL(t, m, `SELECT 42 AS dup, NULL AS "東京👩‍💻", 'omit' AS secret,
		CASE id WHEN 101 THEN '3.0' WHEN 102 THEN CAST('75' AS BLOB)
		WHEN 103 THEN '' WHEN 104 THEN NULL ELSE '東京' END AS dup
		FROM orders ORDER BY id`))
	const draft = "SELECT 'draft'"
	m.queryeditor.SetQuery(draft)
	step(m, controlKey('o'))
	g := m.columnGrid()
	g.Arrange([]render.Column{{Index: 3}, {Index: 2, Hidden: true}, {Index: 1}, {Index: 0}})
	g.SetCursor(3, 1)
	data := g.Data
	overviewCommand(t, m, "histogram")
	for _, w := range []int{32, 33, 44, 57, 58, 59, 72, 80, 115} {
		frame := checkFrame(t, m, w, 18)
		plain := strings.Join(strings.Fields(frame), " ")
		if !utf8.ValidString(frame) || !strings.Contains(plain, "#2 東京👩‍💻 NULL") || strings.Contains(plain, "secret") ||
			!strings.Contains(plain, "#4 dup mixed") || !strings.Contains(plain, "#1 dup number") {
			t.Fatal(frame)
		}
	}
	overviewPress(t, m, tea.KeyEnter)
	if frame := checkFrame(t, m, 80, 24); !strings.Contains(frame, "No text values") || strings.Contains(frame, "Histogram") || !strings.Contains(frame, "NULL     7") {
		t.Fatal(frame)
	}
	overviewPress(t, m, tea.KeyEscape)
	overviewPress(t, m, 'k')
	overviewPress(t, m, tea.KeyEnter)
	frame := checkFrame(t, m, 80, 32)
	plain := strings.Join(strings.Fields(frame), " ")
	for _, want := range []string{"Column profile #4 dup", "SQL results", "NULL 1 Empty 1", "Distinct 3 Binary 1", "Numeric 1 Text 3", "[3, 3]", "3 \"東京\""} {
		if !strings.Contains(plain, want) || strings.Contains(plain, "75") {
			t.Fatalf("wrong mixed column, expected %q\n%s", want, frame)
		}
	}
	for _, key := range []rune{tea.KeyF5, tea.KeyTab, 'q'} {
		overviewPress(t, m, key)
	}
	if current, row, col := m.queryeditor.SelectedCell(); m.dialog != nil || current != data || row != 3 || col != 1 ||
		m.activePanel != panelQuery || !m.queryeditor.Browsing() || m.queryeditor.SQL() != draft || g.ColumnPosition(2) >= 0 {
		t.Fatal("lost SQL draft, cursor, data or hidden column")
	}
}

func TestSampleOverviewWideAndBounded(t *testing.T) {
	m := gridFixture(t, 10000)
	overviewCommand(t, m, "overview")
	o := m.dialog.profile.overview
	if len(o.page) != 10 || o.count != 10000 {
		t.Fatal("profilers must be bounded by the page size")
	}
	first := o.page[0].stats
	overviewPress(t, m, tea.KeyDown)
	if o.page[0].stats != first {
		t.Fatal("recomputed an unchanged page")
	}
	overviewPress(t, m, tea.KeyEnd)
	if frame := checkFrame(t, m, 32, 12); !strings.Contains(frame, "#10000") || len(o.page) != 2 {
		t.Fatal(frame)
	}
	overviewPress(t, m, tea.KeyPgUp)
	if o.cursor != 9997 {
		t.Fatal(o.cursor)
	}
	overviewPress(t, m, tea.KeyHome)
	overviewPress(t, m, tea.KeyPgDown)
	if o.cursor != 2 {
		t.Fatal(o.cursor)
	}
	m.tableview.SetData(&db.QueryResult{Columns: []string{"new"}})
	step(m, tea.WindowSizeMsg{Width: 80, Height: 24})
	if m.dialog != nil {
		t.Fatal("overview survived replacement of the source")
	}
}

func TestSampleOverviewExportMasks(t *testing.T) {
	m, dispatch := demoApp(t)
	typeText(m, ":")
	dispatch(startSQL(t, m, "SELECT 'masked-value' AS dup, 'hidden-value' AS secret, 8 AS dup"))
	step(m, controlKey('o'))
	g := m.columnGrid()
	g.Arrange([]render.Column{{Index: 2}, {Index: 0}, {Index: 1, Hidden: true}})
	m.startExport("results", "json")
	d := m.dialog
	for _, key := range []rune{tea.KeyF2, tea.KeyF3, tea.KeyF4, tea.KeySpace, 'p', tea.KeyEnter} {
		overviewPress(t, m, key)
	}
	o := m.dialog.profile.overview
	frame := checkFrame(t, m, 100, 28)
	if o.count != 2 || o.detail || o.page[1].stats != nil || !strings.Contains(frame, "#1 [masked]") ||
		!strings.Contains(frame, "#3 dup") || strings.Contains(frame, "secret") || strings.Contains(frame, "-value") {
		t.Fatal(frame)
	}
	overviewPress(t, m, tea.KeyHome)
	overviewPress(t, m, tea.KeyEnter)
	frame = checkFrame(t, m, 100, 28)
	if !strings.Contains(frame, "[8, 8]") || strings.Contains(frame, "-value") {
		t.Fatal(frame)
	}
	overviewPress(t, m, 'q')
	if m.dialog != d || !d.export.masked[0] || !d.export.all || !d.export.full || d.export.step != exportMasks || d.offset != 0 {
		t.Fatal("lost the export draft")
	}
}

func TestSampleOverviewProgressAndCancel(t *testing.T) {
	m, _ := demoApp(t)
	typeText(m, ":")
	const sql = "WITH RECURSIVE seq(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM seq WHERE i<1001) SELECT i FROM seq"
	next := step(m, startSQL(t, m, sql)())
	step(m, controlKey('o'))
	overviewCommand(t, m, "overview")
	if frame := checkFrame(t, m, 32, 12); !strings.Contains(frame, "partial") || !strings.Contains(frame, "1 row loaded") || !strings.Contains(frame, "^X cancel") {
		t.Fatal(frame)
	}
	overviewPress(t, m, tea.KeyEnter)
	for next != nil {
		next = step(m, next())
	}
	if frame := checkFrame(t, m, 80, 30); !strings.Contains(frame, "truncated") || !strings.Contains(frame, "1000 rows loaded") ||
		strings.Contains(frame, "partial") || !strings.Contains(frame, "[1, 125.875)") {
		t.Fatal(frame)
	}
	overviewPress(t, m, 'q')
	step(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	next = step(m, startSQL(t, m, "SELECT 1")())
	step(m, controlKey('o'))
	overviewCommand(t, m, "overview")
	step(m, controlKey('x'))
	step(m, next())
	if m.dialog != nil || m.cancelQuery != nil || m.queryeditor.Results() != nil {
		t.Fatal("cancelled sample survived")
	}
}

func TestSampleOverviewLimitsAndEmpty(t *testing.T) {
	m, _ := demoApp(t)
	m.tableview.SetPage(1)
	data := &db.QueryResult{Columns: []string{"note", "empty"}}
	m.tableview.SetData(data)
	overviewCommand(t, m, "overview")
	if frame := checkFrame(t, m, 32, 12); !strings.Contains(frame, "0 rows loaded") || !strings.Contains(frame, "Table page 2") {
		t.Fatal(frame)
	}
	overviewPress(t, m, tea.KeyEnter)
	if frame := checkFrame(t, m, 80, 24); !strings.Contains(frame, "No rows loaded") {
		t.Fatal(frame)
	}
	overviewPress(t, m, 'q')
	long := strings.Repeat("x", 1100)
	for i := range 1001 {
		data.Rows = append(data.Rows, []string{long, ""})
		data.Nulls = append(data.Nulls, []bool{false, i < 200})
	}
	data.Rows[1000][0] = "73"
	m.tableview.SetData(data)
	overviewCommand(t, m, "overview")
	frame := checkFrame(t, m, 32, 12)
	for _, want := range []string{"truncated", "first 1000 rows", "n/a", "NULL 200 Empty 800", "empty"} {
		if !strings.Contains(frame, want) {
			t.Fatal(frame)
		}
	}
	overviewPress(t, m, tea.KeyEnter)
	frame = checkFrame(t, m, 80, 24)
	if !strings.Contains(frame, "1 MiB limit") || !strings.Contains(frame, "1000  Other") || strings.Contains(frame, "Histogram") {
		t.Fatal(frame)
	}
}
