package grid

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/lealencar/lazydb/internal/db"
)

func TestCellNavigationAndDetail(t *testing.T) {
	g := New(&db.QueryResult{Columns: []string{"id", "name"}, Rows: [][]string{{"1", "a"}, {"2", "b"}, {"3", "São Paulo"}}})
	g.Key("G", 12, 4)
	g.Key("l", 12, 4)
	value, ok := g.Selected()
	if !ok || value != "São Paulo" {
		t.Fatalf("cell %q", value)
	}
	g.Key("enter", 30, 5)
	if !strings.Contains(g.View(30, 5), "São Paulo") {
		t.Fatal("full value missing from record")
	}
	g.Key("enter", 30, 5)
	g.Key("h", 30, 5)
	value, _ = g.Selected()
	if value != "3" {
		t.Fatal("row and column selection were not independent")
	}
}

func TestClickVisibleCells(t *testing.T) {
	g := New(&db.QueryResult{
		Columns: []string{"first-column", "second-column", "third", "last"},
		Rows: [][]string{
			{"a", "b", "沖縄", "0"}, {"c", "d", "京都", "1"}, {"e", "f", "大阪", "2"},
			{"g", "h", "東京", "3"}, {"i", "j", "長野", "4"}, {"k", "l", "仙台", "5"},
		},
	})
	const w, h = 22, 5
	g.Key("G", w, h)
	for range 3 {
		g.Key("right", w, h)
	}
	// Find the actual rendered cell after scrolling in both directions.
	// The second column in the viewport follows padded double-width text.
	for _, tc := range []struct {
		y     int
		value string
	}{
		{2, "東京"}, {3, "4"}, {4, "仙台"},
	} {
		for _, view := range []string{g.View(w, h), g.UnfocusedView(w, h)} {
			line := strings.Split(ansi.Strip(view), "\n")[tc.y]
			before, _, ok := strings.Cut(line, tc.value)
			if !ok {
				t.Fatalf("expected %q on %q", tc.value, line)
			}
			x := ansi.StringWidth(before) + ansi.StringWidth(tc.value) - 1
			clicked := g
			if !clicked.Click(x, tc.y, w, h) {
				t.Fatalf("missed %q at %d,%d", tc.value, x, tc.y)
			}
			if got, _ := clicked.Selected(); got != tc.value {
				t.Errorf("selected %q, want %q", got, tc.value)
			}
		}
	}
}

func TestClickNarrowGrid(t *testing.T) {
	g := New(&db.QueryResult{Columns: []string{"city", "n"}, Rows: [][]string{{"東京", "1"}, {"大阪", "2"}}})
	if !g.Click(7, 2, 8, 4) || g.row != 1 || g.col != 1 {
		t.Fatal("missed second column with no gutter")
	}
	if !g.Click(0, 1, 8, 4) || g.row != 0 || g.col != 0 {
		t.Fatal("leftmost cell should start at zero")
	}
	g.Key("right", 1, 3)
	if !g.Click(0, 1, 1, 3) || g.col != 1 {
		t.Fatal("clipped to one terminal cell")
	}
}

func TestClickMissLeavesSelectionUntouched(t *testing.T) {
	g := New(&db.QueryResult{Columns: []string{"a", "b"}, Rows: [][]string{{"1", "2"}}})
	const w, h = 40, 6
	g.Key("right", w, h)
	// Two gutter cells, thirteen cells per padded column and three for the divider.
	for _, p := range [][2]int{{-1, 2}, {2, -1}, {2, 0}, {0, 1}, {1, 1}, {15, 1}, {16, 1}, {17, 1}, {31, 1}, {w, 1}, {2, 3}, {2, h}} {
		if g.Click(p[0], p[1], w, h) || g.row != 0 || g.col != 1 {
			t.Errorf("miss changed selection at %v", p)
		}
	}
	if !g.Click(14, 1, w, h) || g.col != 0 {
		t.Error("padding should belong to the cell")
	}
	g.Key("enter", w, h)
	if g.Click(18, 1, w, h) || g.col != 0 {
		t.Error("record detail accepted a cell click")
	}
	for _, empty := range []Model{New(nil), New(&db.QueryResult{Columns: []string{"id"}})} {
		if empty.Click(2, 2, w, h) {
			t.Error("empty grid accepted a click")
		}
	}
}

func TestPinKeepsSourceIndexes(t *testing.T) {
	g := New(&db.QueryResult{Columns: []string{"customer", "id", "long_description", "amount"}, Rows: [][]string{{"東京", "102", "long long text", "123.45"}}})
	g.Pin(1)
	g.SetCursor(0, 1)
	g.Key("right", 24, 4)
	if s, _ := g.Selected(); s != "東京" {
		t.Fatal(s)
	}
	g.Key("right", 24, 4)
	g.Key("right", 24, 4)
	screen := strings.Split(ansi.Strip(g.View(24, 4)), "\n")
	if !strings.Contains(screen[0], "◆ id") || !strings.Contains(screen[1], "102") || !strings.Contains(screen[1], "123.45") {
		t.Fatal(screen)
	}
	if !g.Click(2, 1, 24, 4) || g.col != 1 {
		t.Fatal("wrong pinned cell")
	}
	for w := 1; w < 68; w++ {
		g.SetCursor(0, 3)
		for _, line := range strings.Split(g.View(w, 4), "\n") {
			if ansi.StringWidth(line) > w {
				t.Fatalf("overflow %d %q", w, line)
			}
		}
	}
	g.Pin(-1)
	g.Key("left", 24, 4)
	if g.col != 2 {
		t.Fatal("unpin lost original column order")
	}
}
