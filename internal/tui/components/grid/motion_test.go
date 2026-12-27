package grid

import (
	"testing"

	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/render"
)

func TestCountedMotionsAndColumnBoundaries(t *testing.T) {
	g := New(&db.QueryResult{
		Columns: []string{"a", "b", "c", "d"},
		Rows:    [][]string{{"a", "b", "c", "d"}, {"e", "f", "g", "h"}, {"i", "j", "k", "l"}},
	})
	g.Arrange([]render.Column{{Index: 2}, {Index: 1, Hidden: true}, {Index: 0}, {Index: 3}})
	g.Pin(3)
	for _, tc := range []struct {
		key                    string
		count, width, row, col int
	}{
		{"0", 0, 20, 0, 3}, {"l", 2, 20, 0, 0}, {"h", 9999, 20, 0, 3},
		{"$", 0, 20, 0, 0}, {"left", 1, 20, 0, 2},
		{"$", 0, 12, 0, 3}, {"0", 0, 12, 0, 2}, // not enough room to pin
		{"right", 1, 12, 0, 0}, {"j", 9999, 12, 2, 0}, {"k", 2, 12, 0, 0},
		{"G", 2, 12, 1, 0}, {"G", 0, 12, 2, 0}, {"g", 1, 12, 0, 0}, {"g", 9999, 12, 2, 0},
	} {
		if !g.Move(tc.key, tc.count, tc.width) || g.row != tc.row || g.col != tc.col {
			t.Fatalf("%+v moved to %d,%d", tc, g.row, g.col)
		}
	}
	for _, key := range []string{"e", "ctrl+y", "enter", "y", "P", "n", "f5"} {
		if g.Move(key, 3, 32) {
			t.Errorf("treated %q as a repeatable motion", key)
		}
	}
	g.Key("enter", 32, 5)
	if g.Move("0", 0, 32) || g.Find("a", false, 1, 32) || !g.Detail() {
		t.Fatal("grid navigation reached record detail")
	}
}

func TestFindInDisplayedOrder(t *testing.T) {
	g := New(&db.QueryResult{
		Columns: []string{"dup", "dup", "dup", "dup"},
		Rows:    [][]string{{"São A", "hidden", "SÃO B", "são C"}, {"東京\n京都", "SÃO hidden", "", "São D"}},
		Nulls:   [][]bool{nil, {false, false, true, false}},
	})
	g.Arrange([]render.Column{{Index: 2}, {Index: 1, Hidden: true}, {Index: 0}, {Index: 3}})
	g.Pin(3) // displayed columns 3, 2, 0
	g.SetCursor(0, 3)
	for _, tc := range []struct {
		term            string
		back            bool
		count, row, col int
	}{
		{"são", false, 1, 0, 2}, {"SÃO", false, 2, 1, 3}, {"São", false, 0, 0, 3},
		{"São", true, 1, 1, 3}, {"São", true, 9999, 0, 3},
		{"東京↵京", true, 1, 1, 0}, {"NULL", false, 1, 1, 2},
	} {
		if !g.Find(tc.term, tc.back, tc.count, 32) || g.row != tc.row || g.col != tc.col {
			t.Fatalf("%+v found %d,%d", tc, g.row, g.col)
		}
	}
	if g.Find("hidden", false, 1, 32) || g.row != 1 || g.col != 2 || g.Data.Rows[1][0] != "東京\n京都" {
		t.Fatal("search exposed hidden data, moved on a miss or changed the source")
	}
}

func TestMotionOnEmptyGridAndSingleCell(t *testing.T) {
	for _, data := range []*db.QueryResult{nil, {}, {Columns: []string{"a", "b"}}} {
		g := New(data)
		g.Move("j", 9999, 32)
		g.Move("$", 0, 32)
		if g.Find("a", false, 9999, 32) || g.row != 0 || g.col != max(0, g.ColumnCount()-1) {
			t.Fatal("empty grid searched headers or lost column navigation")
		}
	}
	g := New(&db.QueryResult{Columns: []string{"n"}, Rows: [][]string{{"👩‍💻"}}})
	if !g.Find("👩‍💻", true, 9999, 1) || g.row != 0 || g.col != 0 {
		t.Fatal("search did not wrap back to the only cell")
	}
}
