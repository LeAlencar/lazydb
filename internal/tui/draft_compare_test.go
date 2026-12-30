package tui

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/history"
	"github.com/lealencar/lazydb/internal/render"
)

func draftCompareOpen(t *testing.T, m *Model) {
	t.Helper()
	step(m, controlKey('k'))
	typeText(m, "drafts")
	comparePress(t, m, tea.KeyEnter)
	if m.comparison == nil || m.comparison.drafts == nil {
		t.Fatal("draft comparison missing")
	}
}

func draftCompareGrid(values ...string) render.Grid {
	data := &db.QueryResult{Columns: []string{"id", "note"}}
	for _, s := range values {
		data.Rows = append(data.Rows, []string{"1", s})
	}
	return render.NewGrid(data)
}

func TestDraftCompareDemo(t *testing.T) {
	m, drive := plainApp(t, &config.Config{}, db.DemoDSN)
	typeText(m, ":")
	const left = "SELECT id,\n  total AS amount\nFROM orders\nWHERE id <= 102"
	const right = "SELECT id,\n  total + 1 AS amount\nFROM orders\nWHERE id >= 102"
	drive(startSQL(t, m, left))
	step(m, controlKey('b'))
	typeText(m, "a")
	drive(startSQL(t, m, right))
	original := m.sqlBuffer
	originalRows := m.queryeditor.Results()
	m.production = true
	draftCompareOpen(t, m)
	checkCues(t, m, panelQuery, "Compare SQL drafts", "Choose Before", "B1", "B2", "PROD")
	comparePress(t, m, tea.KeyEnter, tea.KeyHome, tea.KeyEnter)
	compareScreen(t, m, 32, 12, "Choose a different version")
	comparePress(t, m, tea.KeyDown, tea.KeyEnter)
	checkCues(t, m, panelQuery, "Before B1", "After B2", "-2", "+2", "r compare rows")
	d := m.comparison.drafts
	if !slices.Equal(d.changes, []int{1, 2, 4, 5}) || d.line != 1 {
		t.Fatal("line alignment", d.lines)
	}
	comparePress(t, m, 'n', 'n')
	if d.line != 4 {
		t.Fatal("skipped a difference")
	}
	comparePress(t, m, 'p', 'p', 'p')
	if d.line != 5 {
		t.Fatal("previous edit did not wrap")
	}
	comparePress(t, m, 'n', 'r')
	compareScreen(t, m, 32, 12, "Choose key columns", "Before B1", "After B2")
	comparePress(t, m, tea.KeySpace, tea.KeyEnter)
	for _, width := range []int{32, 55, 56, 80, 111, 112, 113, 144} {
		for _, height := range []int{12, 17, 19, 30} {
			compareScreen(t, m, width, height, "Before B1", "After B2", "SQL", "-2", "Changed", "amount", "tab SQL")
		}
	}
	comparePress(t, m, tea.KeyRight, tea.KeyTab, 'n')
	compareScreen(t, m, 32, 12, "+2", "tab rows", "Before B1", "After B2")
	comparePress(t, m, tea.KeyEnter)
	compareScreen(t, m, 80, 24, "total + 1 AS amount")
	comparePress(t, m, tea.KeyEscape, tea.KeyTab)
	compareScreen(t, m, 32, 12, "Removed")
	comparePress(t, m, tea.KeyRight)
	compareScreen(t, m, 32, 12, "Added")
	comparePress(t, m, tea.KeyBackspace, tea.KeyBackspace)
	compareScreen(t, m, 32, 12, "r compare rows")
	comparePress(t, m, tea.KeyBackspace, tea.KeyBackspace, tea.KeyEscape)
	if m.sqlBuffer != original || m.queryeditor.SQL() != right || m.queryeditor.Results() != originalRows || m.activePanel != panelQuery || m.comparison != nil || !m.production {
		t.Fatal("draft comparison disturbed the session")
	}
}

func TestDraftCompareIdenticalRunsAndTruncation(t *testing.T) {
	m := testApp(t)
	m.reducedMotion = true
	typeText(&m, ":")
	const sql = "SELECT id,note FROM items"
	m.queryeditor.SetQuery(sql)
	a, b := draftCompareGrid("before"), draftCompareGrid("after")
	b.Data.Truncated = true
	m.queryeditor.AddBatch(sql, a, false)
	m.queryeditor.AddBatch(sql, b, false)
	comparePress(t, &m, tea.KeyF11, 'd', tea.KeyDown, tea.KeyEnter, tea.KeyEnter)
	compareScreen(t, &m, 32, 12, "Identical SQL", "Before B1#1", "After B1#2", "truncated")
	comparePress(t, &m, 'n', 'p', 'r', tea.KeySpace, tea.KeyEnter)
	for _, w := range []int{32, 80, 144} {
		compareScreen(t, &m, w, 12, "Identical SQL", "B1#1", "B1#2", "Incomplete", "after truncated", "Changed", `"before"`, `"after"`)
	}
	comparePress(t, &m, tea.KeyTab)
	compareScreen(t, &m, 32, 12, "Incomplete", "after truncated", "B1#1", "B1#2")
	comparePress(t, &m, tea.KeyEscape)
	if m.queryeditor.Results() != b.Data {
		t.Fatal("selected grid changed")
	}
}

func TestDraftCompareMissingStaleAndPartial(t *testing.T) {
	m := testApp(t)
	m.reducedMotion = true
	typeText(&m, ":")
	m.queryeditor.AddBatch("SELECT 1", draftCompareGrid("private"), false)
	m.queryeditor.SetQuery("SELECT 2")
	b := m.addBuffer("SELECT 1")
	m.addWorkspace("other")
	m.queryeditor.SetQuery("other-tab")
	m.activate(0)
	for _, state := range []string{"missing", "partial"} {
		if state == "partial" {
			b.queryeditor.AddBatch("SELECT 1", draftCompareGrid("provisional"), true)
		}
		draftCompareOpen(t, &m)
		comparePress(t, &m, 'H')
		compareScreen(t, &m, 80, 24, "Saved SQL history is off")
		comparePress(t, &m, tea.KeyEnter, tea.KeyEnter, 'r', tea.KeyF5, tea.KeyF6, tea.KeyF8)
		step(&m, tea.PasteMsg{Content: "do not insert"})
		step(&m, controlKey('b'))
		comparePress(t, &m, 'n')
		view := compareScreen(t, &m, 32, 12, "SQL only", "stale", state, "SELECT 1", "SELECT 2")
		if strings.Contains(view, "private") || strings.Contains(view, "provisional") || strings.Contains(view, "other-tab") || m.comparison.step != viewSQLDiff || m.current != 0 || m.prefix {
			t.Fatal("captured or ran unrelated SQL", view)
		}
		comparePress(t, &m, tea.KeyEscape)
	}
	m.activate(1)
	draftCompareOpen(t, &m)
	if len(m.comparison.drafts.versions) != 1 || strings.Contains(checkFrame(t, &m, 80, 24), "SELECT 1") {
		t.Fatal("leaked across tabs")
	}
}

func TestDraftCompareHistoryAndLateReply(t *testing.T) {
	m := testApp(t)
	m.cfg.History = true
	m.queries = history.New(filepath.Join(t.TempDir(), "config.json"), "synthetic")
	sql := "SELECT 1"
	if err := m.queries.Add(sql); err != nil {
		t.Fatal(err)
	}
	if err := m.queries.Add("SELECT 2"); err != nil {
		t.Fatal(err)
	}
	m.queryeditor.SetQuery(sql)
	m.queryeditor.AddBatch(sql, draftCompareGrid("secret"), false)
	draftCompareOpen(t, &m)
	load := step(&m, tea.KeyPressMsg{Code: 'H'})
	if load == nil {
		t.Fatal("history not requested")
	}
	late := load()
	comparePress(t, &m, tea.KeyEscape)
	draftCompareOpen(t, &m)
	step(&m, late)
	if len(m.comparison.drafts.versions) != 2 {
		t.Fatal("history leaked into another comparison")
	}
	load = step(&m, tea.KeyPressMsg{Code: 'H'})
	step(&m, load())
	compareScreen(t, &m, 80, 24, "H1", "H2", "SELECT 2", "SELECT 1")
	comparePress(t, &m, tea.KeyEnter, tea.KeyEnter, 'r')
	compareScreen(t, &m, 32, 12, "Before H1", "After H2", "missing", "SQL only")
	if rows, err := m.queries.Recent(t.Context()); err != nil || len(rows) != 2 || rows[0].Query != "SELECT 2" {
		t.Fatal("comparison changed history")
	}
}

func TestDraftCompareDuplicateKeysAndLongUnicode(t *testing.T) {
	m := testApp(t)
	long := strings.Repeat("東京 e\u0301 👩‍💻 ", 100) + "\x1b[2Jtail"
	m.queryeditor.AddBatch("SELECT\n\t"+long, draftCompareGrid("secret1", "secret2"), false)
	m.queryeditor.AddBatch("SELECT\n "+long, draftCompareGrid("new"), false)
	draftCompareOpen(t, &m)
	comparePress(t, &m, tea.KeyDown, tea.KeyEnter, tea.KeyEnter)
	compareScreen(t, &m, 32, 12, "-2", "⇥東京", "+2", "…")
	comparePress(t, &m, tea.KeyEnter, tea.KeyEnd)
	compareScreen(t, &m, 80, 24, "tail")
	if strings.Contains(m.View().Content, "\x1b[2J") || m.dialog.copyText != "" {
		t.Fatal("raw control or clipboard action in line preview")
	}
	comparePress(t, &m, tea.KeyEscape, 'r', tea.KeySpace, tea.KeyEnter)
	if s := compareScreen(t, &m, 80, 24, "before: duplicate key at rows 1 and 2"); strings.Contains(s, "secret") {
		t.Fatal("row in error", s)
	}
	comparePress(t, &m, tea.KeyDown, tea.KeySpace, tea.KeyEnter)
	if m.comparison.diff == nil {
		t.Fatal("composite keys did not disambiguate rows")
	}
	pool, err := db.Open(t.Context(), db.DemoDSN, true)
	if err != nil {
		t.Fatal(err)
	}
	step(&m, connectionMsg{pool: pool})
	if m.comparison != nil || strings.Contains(ansi.Strip(m.View().Content), "tail") {
		t.Fatal("reconnect retained the comparison")
	}
}

func TestDraftLineAlignment(t *testing.T) {
	for _, pair := range [][2]string{{"", ""}, {"a\nb\nc", "a\nx\nb\nc"}, {"\n\na\na", "a\n\na\n"}, {"a\tb", "a b"}, {"SELECT 1", "SELECT 1\n"}, {strings.Repeat("x\n", 10000), strings.Repeat("x\n", 9999)}} {
		var left, right []string
		edits := 0
		for _, l := range compareDraftLines(pair[0], pair[1]) {
			if l.before != 0 {
				left = append(left, l.text)
				if l.before != len(left) {
					t.Fatal("before index")
				}
			}
			if l.after != 0 {
				right = append(right, l.text)
				if l.after != len(right) {
					t.Fatal("after index")
				}
			}
			if l.changed() {
				edits++
			}
		}
		if strings.Join(left, "\n") != pair[0] || strings.Join(right, "\n") != pair[1] || (edits == 0) != (pair[0] == pair[1]) {
			t.Fatal("diff lost original lines")
		}
	}
}
