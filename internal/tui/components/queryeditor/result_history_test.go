package queryeditor

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/render"
)

func TestResultsPreserveRecordAndDraftSelection(t *testing.T) {
	m := setupModel()
	m.SetSize(44, 14)
	first := sampleResult()
	first.Rows[1][1] = strings.Repeat("line\n東京 ", 80)
	m, _ = m.Update(QueryResultMsg{Query: "SELECT * FROM users", Result: first})
	m, _ = m.Update(ctrlKeyPress("ctrl+o"))
	m, _ = m.Update(keyPress('j'))
	m, _ = m.Update(keyPress('l'))
	m, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m.Scroll(3)
	record := m.results.View(43, 5)
	m, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})

	const selected = "SELECT '東京'"
	const draft = "SELECT 1 UNION " + selected
	m.SetQuery(draft)
	for range selected {
		m, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyLeft, Mod: tea.ModShift})
	}
	submitted := m.RunStatement("sqlite")().(ExecuteQueryMsg).Query
	second := &db.QueryResult{Columns: []string{"city"}, Rows: [][]string{{"東京"}}}
	m, _ = m.Update(QueryResultMsg{Query: submitted, Result: second})
	if m.ResultSQL() != selected || m.MoveResult(1) || !m.MoveResult(-1) || m.MoveResult(-1) {
		t.Fatal("wrong SQL or moved past a history boundary")
	}
	if m.Browsing() || m.SQL() != draft || m.textarea.SelectedText() != selected {
		t.Fatal("switching results modified the active selection or draft")
	}
	m, _ = m.Update(ctrlKeyPress("ctrl+o"))
	if got, row, col := m.SelectedCell(); got != first || row != 1 || col != 1 || !m.results.Detail() || m.results.View(43, 5) != record {
		t.Fatal("the first record lost its selection or scroll offset")
	}
	if v, ok := m.results.Selected(); !ok || v != first.Rows[1][1] {
		t.Fatal("copy source lost the raw value")
	}
	if !m.MoveResult(1) || !m.Browsing() || m.Results() != second || m.results.Detail() || m.ResultSQL() != selected {
		t.Fatal("the second grid inherited record state")
	}
	m, _ = m.Update(ctrlKeyPress("ctrl+o"))
	if m.textarea.SelectedText() != selected || m.RunStatement("sqlite")().(ExecuteQueryMsg).Query != selected {
		t.Fatal("F6 no longer targets the original selection")
	}
}

func TestResultCountAndExecutionOrder(t *testing.T) {
	m := setupModel()
	for i := range maxResults + 2 {
		m, _ = m.Update(QueryResultMsg{Query: fmt.Sprintf("SELECT %d", i), Result: sampleResult()})
	}
	if len(m.recent) != maxResults || m.recent[0].query != "SELECT 2" {
		t.Fatal("result count limit did not evict the oldest executions")
	}
	newest := m.Results()
	m.MoveResult(-1)
	m.MoveResult(-1)
	// A fresh run of the same SQL still gets its own grid, even when the
	// previously selected result is in the middle of the list.
	repeated := m.ResultSQL()
	m, _ = m.Update(QueryResultMsg{Query: repeated, Result: sampleResult()})
	if len(m.recent) != maxResults || !m.MoveResult(-1) || m.Results() != newest {
		t.Fatal("new execution discarded forward results or reused a prior grid")
	}
	m.SetQuery("keep this draft")
	m.SetTarget("other")
	if m.Results() != nil || m.ResultSQL() != "" || m.MoveResult(-1) || m.SQL() != "keep this draft" {
		t.Fatal("a new connection inherited results or lost the draft")
	}
}

func TestResultByteBudget(t *testing.T) {
	m := setupModel()
	// Share the fixture text. The budget charges every cell in every set.
	value := strings.Repeat("a", 1<<20)
	large := func(rows int) render.Grid {
		data := &db.QueryResult{Columns: []string{"payload"}}
		for range rows {
			data.Rows = append(data.Rows, []string{value})
		}
		return render.Grid{Data: data}
	}
	m.AddBatch("oldest", large(1), false)
	m.AddBatch("old", large(8), false)
	m.AddBatch("small", large(1), false)
	m.AddBatch("new", large(8), false)
	if len(m.recent) != 2 || m.recent[0].query != "small" || m.ResultSQL() != "new" {
		t.Fatal("expected just the newest suffix within the byte budget")
	}
	over := large(maxResultBytes / len(value))
	over.Data.Truncated = true
	m.AddBatch("oversized", over, false)
	m.SetSize(32, 12)
	view := ansi.Strip(m.View())
	if m.Results() != over.Data || !strings.Contains(view, "live only") || !strings.Contains(view, "truncated") {
		t.Fatal("oversized grid lost its export or warning", view)
	}
	if results := m.ComparisonResults(); len(results) != 2 || results[0].Query != "small" || results[1].Query != "new" ||
		results[1].Result != m.recent[1].results.Data || m.Results() != over.Data {
		t.Fatal("comparison copied rows, moved the cursor or offered an evicted or live-only result")
	}
	if len(m.recent) != 2 || !m.MoveResult(-1) || m.ResultSQL() != "new" || m.MoveResult(1) {
		t.Fatal("oversized result displaced or entered history")
	}
	r := &db.QueryResult{Columns: []string{"東京"}, Command: "SELECT 1", Rows: [][]string{{""}}}
	if resultBytes(r, "q")-resultBytes(&db.QueryResult{Columns: []string{""}, Rows: r.Rows}, "") != int64(len("東京SELECT 1q")) {
		t.Fatal("query, command or column bytes were not counted")
	}
}

func TestEmptyResultsAndCommands(t *testing.T) {
	m := setupModel()
	empty := &db.QueryResult{Columns: []string{"id"}}
	m, _ = m.Update(QueryResultMsg{Query: "SELECT 1 WHERE FALSE", Result: empty})
	m, _ = m.Update(QueryResultMsg{Query: "SELECT 1", Result: sampleResult()})
	m, _ = m.Update(ctrlKeyPress("ctrl+o"))
	if !m.MoveResult(-1) || m.Results() != empty || !m.Browsing() {
		t.Fatal("empty result was skipped")
	}
	m, _ = m.Update(ctrlKeyPress("ctrl+o"))
	if m.Browsing() {
		t.Fatal("could not leave empty grid")
	}
	m, _ = m.Update(QueryResultMsg{Query: "UPDATE t SET n = 1", Result: &db.QueryResult{Command: "UPDATE 5"}})
	if len(m.recent) != 2 || !strings.Contains(ansi.Strip(m.View()), "UPDATE 5") || !m.MoveResult(-1) || m.ResultSQL() != "SELECT 1" {
		t.Fatal("command tag took a result slot or obscured the latest grid")
	}
}

func TestResultHeadingKeepsSQLSeparateFromDisplay(t *testing.T) {
	m := setupModel()
	m.SetQuery("draft")
	const sql = "SELECT '東京\x1b[2J'\nFROM t"
	data := sampleResult()
	data.Truncated = true
	m, _ = m.Update(QueryResultMsg{Query: sql, Result: data})
	m, _ = m.Update(QueryResultMsg{Query: "other", Result: sampleResult()})
	m.MoveResult(-1)
	screen := ansi.Strip(m.View())
	if !strings.Contains(screen, "SELECT '東京␛[2J'↵FROM t") || m.ResultSQL() != sql || m.SQL() != "draft" {
		t.Fatal("wrong source or unsafe result heading", screen)
	}
	m.SetSize(32, 12)
	if view := ansi.Strip(m.View()); !strings.Contains(view, "truncated") || !strings.Contains(view, "Results 1/2") {
		t.Fatal(view)
	}
}
