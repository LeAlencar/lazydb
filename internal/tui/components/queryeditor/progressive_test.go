package queryeditor

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/render"
)

func TestProgressiveGridKeepsViewport(t *testing.T) {
	m := setupModel()
	m.SetSize(40, 12)
	m.SetQuery("SELECT * FROM t")
	m.Run()
	data := &db.QueryResult{Columns: []string{"id", "name"}}
	for i := range 20 {
		data.Rows = append(data.Rows, []string{fmt.Sprint(i), fmt.Sprintf("row%02d", i)})
	}
	m.AddBatch(m.SQL(), render.NewGrid(data), true)
	x, y := screenCell(t, m, "row01")
	if !m.Click(x, y) {
		t.Fatal("partial cell not clickable")
	}
	m.Scroll(18)
	x, y = screenCell(t, m, "row19")
	for _, more := range []bool{true, false} {
		batch := &db.QueryResult{Columns: data.Columns, Rows: [][]string{{strings.Repeat("界", 50), "later"}}}
		m.AddBatch(m.SQL(), render.NewGrid(batch), more)
		if x2, y2 := screenCell(t, m, "row19"); x != x2 || y != y2 {
			t.Fatalf("viewport jumped from (%d,%d) to (%d,%d)", x, y, x2, y2)
		}
		if got, row, col := m.SelectedCell(); !m.Browsing() || got != data || row != 19 || col != 1 {
			t.Fatalf("selection changed: %d,%d", row, col)
		}
	}
	if !m.Click(x, y) {
		t.Fatal("frozen viewport lost hit testing")
	}
	if _, row, col := m.SelectedCell(); row != 19 || col != 1 {
		t.Fatalf("click moved to %d,%d", row, col)
	}
	m.Scroll(1)
	if value, ok := m.results.Selected(); !ok || value != "later" {
		t.Fatal("new rows unreachable")
	}
}

func TestProgressiveRecordKeepsOffset(t *testing.T) {
	m := setupModel()
	m.SetSize(34, 13)
	m.SetQuery("SELECT note FROM t")
	m.Run()
	data := &db.QueryResult{Columns: []string{"note"}, Rows: [][]string{{strings.Repeat("a long note ", 100)}}}
	m.AddBatch(m.SQL(), render.NewGrid(data), true)
	m, _ = m.Update(ctrlKeyPress("ctrl+o"))
	m, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	before := m.results.View(33, 5)
	m.Scroll(3)
	scrolled := m.results.View(33, 5)
	if scrolled == before {
		t.Fatal("record did not scroll")
	}
	m.AddBatch(m.SQL(), render.NewGrid(&db.QueryResult{Columns: data.Columns, Rows: [][]string{{"other"}}}), true)
	m.AddBatch(m.SQL(), render.NewGrid(&db.QueryResult{Columns: data.Columns, Command: "SELECT 2"}), false)
	if !m.Browsing() || !m.results.Detail() || m.results.View(33, 5) != scrolled || m.Results().Command != "SELECT 2" {
		t.Fatal("completion reset the open record")
	}
	m, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyRight})
	if !m.results.Detail() || !strings.Contains(m.results.View(33, 5), "other") {
		t.Fatal("record could not step into the appended batch")
	}
	m, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if _, row, col := m.SelectedCell(); row != 1 || col != 0 || !strings.Contains(m.results.View(33, 5), "other") {
		t.Fatal("the frozen viewport hid the new selection")
	}
}
