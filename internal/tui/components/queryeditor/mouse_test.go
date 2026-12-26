package queryeditor

import (
	"fmt"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/render"
)

// screenCell finds a label on the actual panel, including padding and border.
func screenCell(t *testing.T, m Model, label string) (int, int) {
	t.Helper()
	for y, line := range strings.Split(ansi.Strip(m.View()), "\n") {
		if before, _, found := strings.Cut(line, label); found {
			return ansi.StringWidth(before), y
		}
	}
	t.Fatalf("%q not visible on screen:\n%s", label, ansi.Strip(m.View()))
	return 0, 0
}

func TestClickWrappedSQL(t *testing.T) {
	m := setupModel()
	m.SetSize(23, 30)
	const sql = "SELECT an_identifier\nFROM '東京e\u0301x'\nWHERE id = 1"
	m.SetQuery(sql)
	for _, tc := range []struct {
		label        string
		dx, row, col int
	}{
		{"an_identifier", 0, 0, 7},
		{"東京", 1, 1, 6},
		{"東京", 2, 1, 7},
		{"e\u0301x", 1, 1, 10},
		{"WHERE", 3, 2, 3},
		{"SELECT", -3, 0, 0},
	} {
		x, y := screenCell(t, m, tc.label)
		m.Click(x+tc.dx, y)
		if m.textarea.Line() != tc.row || m.textarea.Column() != tc.col || m.textarea.Value() != sql {
			t.Errorf("%q: row %d, col %d, want %d, %d", tc.label, m.textarea.Line(), m.textarea.Column(), tc.row, tc.col)
		}
	}
	x, y := screenCell(t, m, "an_identifier")
	m.Click(x, y)
	m, _ = m.Update(keyPress('x'))
	if m.textarea.Value() != "SELECT xan_identifier\nFROM '東京e\u0301x'\nWHERE id = 1" {
		t.Error("insertion did not land at clicked character")
	}
}

func TestClickCenteredSQL(t *testing.T) {
	m := setupModel()
	m.SetSize(40, 12)
	var lines []string
	for i := 1; i <= 20; i++ {
		lines = append(lines, fmt.Sprintf("line%02d", i))
	}
	m.SetQuery(strings.Join(lines, "\n"))
	x, y := screenCell(t, m, "line18")
	m.Click(x+2, y)
	if m.textarea.Line() != 17 || m.textarea.Column() != 2 {
		t.Fatalf("wrong centered target %d,%d", m.textarea.Line(), m.textarea.Column())
	}
	m.SetFocused(false)
	x, y = screenCell(t, m, "line02")
	m.Click(x+1, y)
	if m.textarea.Line() != 1 || m.textarea.Column() != 1 {
		t.Fatalf("wrong inactive target %d,%d", m.textarea.Line(), m.textarea.Column())
	}
}

func TestMouseResultsUseOriginalWindow(t *testing.T) {
	m := setupModel()
	const sql = "SELECT * FROM users"
	m.SetQuery(sql)
	r := &db.QueryResult{Columns: []string{"id", "name"}}
	for i := 0; i < 60; i++ {
		r.Rows = append(r.Rows, []string{fmt.Sprint(i), fmt.Sprintf("user%02d", i)})
	}
	m, _ = m.Update(QueryResultMsg{Result: r})
	m.Scroll(30)
	m, _ = m.Update(ctrlKeyPress("ctrl+o"))
	if m.Browsing() {
		t.Fatal("expected editing mode")
	}
	x, y := screenCell(t, m, "user28")
	m.Click(x, y)
	if selected, ok := m.results.Selected(); !m.Browsing() || !ok || selected != "user28" {
		t.Fatalf("unexpected selection %q after panel grew", selected)
	}
	m.Scroll(1)
	if selected, _ := m.results.Selected(); selected != "user29" {
		t.Errorf("wheel down: %q", selected)
	}
	m.Scroll(-1)
	if selected, _ := m.results.Selected(); selected != "user28" {
		t.Errorf("wheel up: %q", selected)
	}
	x, y = screenCell(t, m, "SELECT")
	m.Click(x+2, y)
	if m.Browsing() || m.textarea.Column() != 2 || m.textarea.Value() != sql {
		t.Fatal("SQL click must resume editing without modifying the source")
	}
}

func TestMouseIgnoresEmptyResultsAndBorder(t *testing.T) {
	m := setupModel()
	m.SetQuery("SELECT 1")
	m.Scroll(1)
	m.Click(5, m.height-2)
	m.Click(-1, 2)
	m.Click(3, 0)
	if m.Browsing() || m.textarea.Column() != 8 {
		t.Error("unexpected mouse interaction")
	}
	m, _ = m.Update(QueryResultMsg{Result: sampleResult()})
	m.Click(4, 2+m.editorHeight())
	m.Scroll(0)
	if m.Browsing() {
		t.Error("heading click must not select a result")
	}
}

func TestSQLPositionTabAndCursorWrap(t *testing.T) {
	if row, col := render.SQLPosition("a\tb", 20, -1, 0, 8, 0); row != 0 || col != 1 {
		t.Errorf("tab click: %d,%d", row, col)
	}
	if row, col := render.SQLPosition("1234\nnext", 8, 0, 4, 4, 1); row != 0 || col != 4 {
		t.Errorf("wrapped end-of-line cursor: %d,%d", row, col)
	}
}
