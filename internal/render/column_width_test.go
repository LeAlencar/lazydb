package render

import (
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/lealencar/lazydb/internal/db"
)

func TestColumnWidthsFollowSourceAndViewport(t *testing.T) {
	data := &db.QueryResult{
		Columns: []string{"id", "支店", "Café 👩‍💻", "hidden"},
		Rows:    [][]string{{"5", "東京駅", "Café 👩‍💻", "raw"}},
	}
	g := NewGrid(data)
	before := g.Table(120, false)
	order := []Column{{Index: 1, Width: 5}, {Index: 3, Hidden: true, Width: 1}, {Index: 2, Width: 9999}, {Index: 0}}
	g.Arrange(order)
	g.Pin(0)
	g.SetSort(1, false)
	order[0].Width = 12
	want := []Column{{Index: 1, Width: 5}, {Index: 3, Hidden: true, Width: 3}, {Index: 2, Width: 120}, {Index: 0}}
	if !slices.Equal(g.ColumnOrder(), want) || g.ColumnWidth(200, 1) != 5 || g.ColumnWidth(200, 2) != 120 {
		t.Fatalf("bad bounded widths %v", g.ColumnOrder())
	}
	if !strings.Contains(ansi.Strip(g.Window(200, 4, 0, 1)), "東京…") || g.Table(120, false) != before {
		t.Fatal("wide character truncation or CLI output changed")
	}
	for width := 1; width <= 160; width++ {
		for _, col := range []int{0, 1, 2} {
			v := g.viewport(width, 3, 0, col)
			if !slices.Contains(v.columns, col) || slices.Contains(v.columns, 3) {
				t.Fatalf("width %d selected %d viewport %v", width, col, v.columns)
			}
			x := v.gutter
			for i, src := range v.columns {
				last := x + v.widths[i] - 1
				header, ok := g.HeaderAt(last, width, col)
				_, cell, hit := g.CellAt(last, 1, width, 3, 0, col)
				if !ok || !hit || header != src || cell != src || last >= width {
					t.Fatalf("width %d lost source %d at %d", width, src, last)
				}
				x = last + gridGap + 1
			}
			for _, view := range []string{g.Window(width, 3, 0, col), g.Skeleton(width, 3, col)} {
				for _, line := range strings.Split(view, "\n") {
					if ansi.StringWidth(line) > width {
						t.Fatalf("overflow at %d cells: %q", width, line)
					}
				}
			}
		}
	}
	g.Pin(2)
	if g.ColumnWidth(50, 2) != 16 || g.ColumnWidth(400, 2) != 120 || !slices.Equal(g.ColumnOrder(), want) {
		t.Fatal("clipping a pinned field changed the request")
	}
}
