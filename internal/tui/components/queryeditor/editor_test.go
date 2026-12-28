package queryeditor

import (
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/lealencar/lazydb/internal/db"
)

func keyPress(r rune) tea.KeyPressMsg {
	return tea.KeyPressMsg{Code: r, Text: string(r)}
}

func ctrlKeyPress(key string) tea.KeyPressMsg {
	return tea.KeyPressMsg{Code: -1, Text: key}
}

func setupModel() Model {
	m := New()
	m.SetSize(120, 30)
	m.SetFocused(true)
	return m
}

func sampleResult() *db.QueryResult {
	return &db.QueryResult{
		Columns: []string{"id", "name", "email"},
		Rows: [][]string{
			{"1", "Alice", "alice@example.com"},
			{"2", "Bob", "bob@example.com"},
		},
	}
}

func TestNew(t *testing.T) {
	m := New()
	if m.focused {
		t.Error("new model should not be focused")
	}
	if m.loading {
		t.Error("new model should not be loading")
	}
	if m.historyIdx != -1 {
		t.Errorf("historyIdx should be -1, got %d", m.historyIdx)
	}
	if len(m.history) != 0 {
		t.Error("history should be empty")
	}
}

func TestSetSize(t *testing.T) {
	m := New()
	m.SetSize(100, 40)
	if m.width != 100 {
		t.Errorf("width = %d, want 100", m.width)
	}
	if m.height != 40 {
		t.Errorf("height = %d, want 40", m.height)
	}
}

func TestSetFocused(t *testing.T) {
	m := New()
	m.SetFocused(true)
	if !m.focused {
		t.Error("model should be focused after SetFocused(true)")
	}
	m.SetFocused(false)
	if m.focused {
		t.Error("model should not be focused after SetFocused(false)")
	}
}

func TestExecuteEmptyQuery(t *testing.T) {
	m := setupModel()
	// textarea is empty, ctrl+enter should do nothing
	msg := tea.KeyPressMsg{Code: -1, Text: "ctrl+enter"}
	updated, cmd := m.Update(msg)
	if cmd != nil {
		t.Error("empty query should not produce a command")
	}
	if updated.loading {
		t.Error("should not be loading after empty query")
	}
}

func TestExecuteQuery(t *testing.T) {
	m := setupModel()
	m.textarea.SetValue("SELECT 1")

	msg := tea.KeyPressMsg{Code: -1, Text: "ctrl+enter"}
	updated, cmd := m.Update(msg)

	if !updated.loading {
		t.Error("should be loading after executing query")
	}
	if cmd == nil {
		t.Fatal("should produce a command")
	}

	// The command should produce an ExecuteQueryMsg
	result := cmd()
	execMsg, ok := result.(ExecuteQueryMsg)
	if !ok {
		t.Fatalf("expected ExecuteQueryMsg, got %T", result)
	}
	if execMsg.Query != "SELECT 1" {
		t.Errorf("query = %q, want %q", execMsg.Query, "SELECT 1")
	}
}

func TestQueryResult(t *testing.T) {
	m := setupModel()
	result := sampleResult()
	msg := QueryResultMsg{Result: result, Query: "SELECT * FROM users"}

	updated, _ := m.Update(msg)

	if updated.loading {
		t.Error("should not be loading after result")
	}
	if updated.err != "" {
		t.Errorf("should not have error, got %q", updated.err)
	}
	if len(updated.results.Data.Rows) != 2 {
		t.Errorf("rowCount = %d, want 2", len(updated.results.Data.Rows))
	}
	if updated.results.Data == nil {
		t.Error("results should not be empty")
	}
}

func TestQueryError(t *testing.T) {
	m := setupModel()
	msg := QueryErrMsg{Err: errors.New("relation does not exist"), Query: "SELECT * FROM bad"}

	updated, _ := m.Update(msg)

	if updated.loading {
		t.Error("should not be loading after error")
	}
	if updated.err == "" {
		t.Error("should have error message")
	}
	if !strings.Contains(updated.err, "Query failed") || strings.Contains(updated.err, "relation does not exist") {
		t.Errorf("error = %q, expected a fixed diagnostic", updated.err)
	}
}

func TestQueryHistory(t *testing.T) {
	m := setupModel()

	// Execute two queries
	m.textarea.SetValue("SELECT 1")
	m, _ = m.Update(tea.KeyPressMsg{Code: -1, Text: "ctrl+enter"})

	m.loading = false // simulate completion
	m.textarea.SetValue("SELECT 2")
	m, _ = m.Update(tea.KeyPressMsg{Code: -1, Text: "ctrl+enter"})
	m.loading = false

	if len(m.history) != 2 {
		t.Fatalf("history length = %d, want 2", len(m.history))
	}
	if m.history[0] != "SELECT 1" || m.history[1] != "SELECT 2" {
		t.Errorf("history = %v, want [SELECT 1, SELECT 2]", m.history)
	}

	// Type a new draft
	m.textarea.SetValue("SELECT 3")

	// ctrl+p should go to "SELECT 2"
	m, _ = m.Update(tea.KeyPressMsg{Code: -1, Text: "ctrl+p"})
	if m.textarea.Value() != "SELECT 2" {
		t.Errorf("after ctrl+p: value = %q, want %q", m.textarea.Value(), "SELECT 2")
	}

	// ctrl+p again should go to "SELECT 1"
	m, _ = m.Update(tea.KeyPressMsg{Code: -1, Text: "ctrl+p"})
	if m.textarea.Value() != "SELECT 1" {
		t.Errorf("after 2x ctrl+p: value = %q, want %q", m.textarea.Value(), "SELECT 1")
	}

	// ctrl+n should go back to "SELECT 2"
	m, _ = m.Update(tea.KeyPressMsg{Code: -1, Text: "ctrl+n"})
	if m.textarea.Value() != "SELECT 2" {
		t.Errorf("after ctrl+n: value = %q, want %q", m.textarea.Value(), "SELECT 2")
	}

	// ctrl+n again should restore draft "SELECT 3"
	m, _ = m.Update(tea.KeyPressMsg{Code: -1, Text: "ctrl+n"})
	if m.textarea.Value() != "SELECT 3" {
		t.Errorf("after 2x ctrl+n: value = %q, want %q", m.textarea.Value(), "SELECT 3")
	}
}

func TestHistoryNoDuplicates(t *testing.T) {
	m := setupModel()

	m.textarea.SetValue("SELECT 1")
	m, _ = m.Update(tea.KeyPressMsg{Code: -1, Text: "ctrl+enter"})
	m.loading = false

	m.textarea.SetValue("SELECT 1")
	m, _ = m.Update(tea.KeyPressMsg{Code: -1, Text: "ctrl+enter"})
	m.loading = false

	if len(m.history) != 1 {
		t.Errorf("history length = %d, want 1 (no duplicates)", len(m.history))
	}
}

func TestHistoryEmptyNavigation(t *testing.T) {
	m := setupModel()

	// ctrl+p with no history should do nothing
	m, _ = m.Update(tea.KeyPressMsg{Code: -1, Text: "ctrl+p"})
	if m.historyIdx != -1 {
		t.Errorf("historyIdx = %d, want -1", m.historyIdx)
	}

	// ctrl+n with no history should do nothing
	m, _ = m.Update(tea.KeyPressMsg{Code: -1, Text: "ctrl+n"})
	if m.historyIdx != -1 {
		t.Errorf("historyIdx = %d, want -1", m.historyIdx)
	}
}

func TestViewRendering(t *testing.T) {
	m := setupModel()

	// Default view should show placeholder text
	view := m.View()
	if !strings.Contains(view, "SQL") {
		t.Error("view should contain 'SQL' title")
	}
	if !strings.Contains(view, "Results") {
		t.Error("view should contain 'Results' section")
	}
}

func TestViewWithError(t *testing.T) {
	m := setupModel()
	m, _ = m.Update(QueryErrMsg{Err: errors.New("syntax error"), Query: "bad sql"})

	view := m.View()
	if !strings.Contains(view, "Query failed") || strings.Contains(view, "syntax error") {
		t.Error("view should show error message")
	}
}

func TestViewWithResults(t *testing.T) {
	m := setupModel()
	m, _ = m.Update(QueryResultMsg{Result: sampleResult(), Query: "SELECT * FROM users"})

	view := m.View()
	if !strings.Contains(view, "2 rows") {
		t.Error("view should show row count")
	}
}

func TestFocusBorderColor(t *testing.T) {
	m := setupModel()

	// Focused view should contain purple border
	m.SetFocused(true)
	focusedView := m.View()

	m.SetFocused(false)
	unfocusedView := m.View()

	// They should be different (focused has purple border)
	if focusedView == unfocusedView {
		t.Error("focused and unfocused views should differ")
	}
}

func TestBookmarkReadRejectsCancelledEditorSubmission(t *testing.T) {
	m := New()
	m.SetQuery("SELECT 1")
	delayed := m.Run()().(ExecuteQueryMsg)
	m.CancelRun()
	if !m.BeginRead() || m.TakeRun(delayed) || !m.Running() {
		t.Fatal("a queued editor submission must not take over a bookmark read")
	}
}
