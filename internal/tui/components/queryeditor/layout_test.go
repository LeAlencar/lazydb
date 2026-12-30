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

func TestPaneLayoutSideBySideInput(t *testing.T) {
	m := setupModel()
	m.SetQuery("SELECT '東京' AS place")
	data := &db.QueryResult{Columns: []string{"id", "place"}}
	for i := range 50 {
		data.Rows = append(data.Rows, []string{fmt.Sprint(i), fmt.Sprintf("京都-%02d", i)})
	}
	m.AddBatch(m.SQL(), render.NewGrid(data), true)
	m.SetResultLayout(true, 70)
	for _, w := range []int{120, 65, 64, 32, 120} {
		m.SetSize(w, 14)
		view := ansi.Strip(m.View())
		lines := strings.Split(view, "\n")
		if len(lines) != 14 || strings.Contains(lines[0], "Results") != (w >= 65) || !strings.Contains(view, "partial") {
			t.Fatal("wrong fallback or progress", view)
		}
		for _, line := range lines {
			if ansi.StringWidth(line) != w {
				t.Fatal("wrong width", line)
			}
		}
	}
	x, y := screenCell(t, m, "京都-03")
	if !m.Click(x, y) || !m.Browsing() {
		t.Fatal("missed the right grid")
	}
	if _, row, col := m.SelectedCell(); row != 3 || col != 1 {
		t.Fatal("wrong result offset", row, col)
	}
	m, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyPgDown})
	if _, row, _ := m.SelectedCell(); row != 3+m.results.PageRows(13) {
		t.Fatal("paging ignored visible grid height")
	}
	x, y = screenCell(t, m, "東京")
	m.Click(x+1, y)
	m, _ = m.Update(keyPress('X'))
	if m.Browsing() || m.SQL() != "SELECT 'X東京' AS place" {
		t.Fatal("caret missed the wide glyph", m.SQL())
	}
}

func TestPaneLayoutFocusRestoresPreferredSplit(t *testing.T) {
	m := setupModel()
	m.SetQuery("SELECT 1")
	m.AddBatch(m.SQL(), render.NewGrid(&db.QueryResult{Columns: []string{"id"}, Rows: [][]string{{"1"}}}), false)
	m.SetResultLayout(true, 70)
	m.SetSize(100, 18)
	before := m.View()
	if !m.sideBySide() || !strings.Contains(strings.Split(ansi.Strip(before), "\n")[0], "Results") {
		t.Fatal("expected a horizontal split")
	}
	m.SetFocusMode(true)
	m.SetSize(100, 18)
	if m.sideBySide() || m.editorWidth() != 100 || m.editorHeight() != 16 || strings.Contains(ansi.Strip(m.View()), "Results") {
		t.Fatal("editor focus should temporarily hide the grid")
	}
	m.browsing = true
	m.SetSize(100, 18)
	if m.editorHeight() != 0 || m.ResultWidth() != 99 || m.resultArea().height != 16 {
		t.Fatal("result focus should take the full grid area")
	}
	m.browsing = false
	m.SetFocusMode(false)
	m.SetSize(100, 18)
	if m.View() != before {
		t.Fatal("focus changed the preferred split")
	}
}
