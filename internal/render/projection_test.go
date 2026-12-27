package render

import (
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/lealencar/lazydb/internal/db"
)

func TestProjectionViewportUsesSourceOrdinals(t *testing.T) {
	g := NewGrid(&db.QueryResult{
		Columns: []string{"id", "name", "name", "数", "city"},
		Rows:    [][]string{{"102", "hidden", "Café 👩‍💻", "30", "東京"}},
		Numeric: []bool{true, false, false, true, false},
	})
	g.Arrange([]Column{{Index: 4}, {Index: 1, Hidden: true}, {Index: 3}, {Index: 0}, {Index: 2}})
	g.SetSort(3, true)
	g.Pin(0)
	for width := 1; width <= 96; width++ {
		want := []int{4, 3, 0, 2}
		if width >= 18 {
			want = []int{0, 4, 3, 2}
		}
		for pos, c := range want {
			left, right := g.StepColumn(width, c, -1), g.StepColumn(width, c, 1)
			if left != want[max(0, pos-1)] || right != want[min(len(want)-1, pos+1)] {
				t.Fatalf("width %d column %d moved to %d/%d", width, c, left, right)
			}
			v := g.viewport(width, 3, 0, c)
			if !slices.Contains(v.columns, c) || slices.Contains(v.columns, 1) {
				t.Fatalf("width %d column %d viewport %v", width, c, v.columns)
			}
			x := v.gutter
			for i, raw := range v.columns {
				target := x + v.widths[i] - 1
				header, hit := g.HeaderAt(target, width, c)
				_, cell, ok := g.CellAt(target, 1, width, 3, 0, c)
				if !hit || !ok || header != raw || cell != raw {
					t.Fatalf("width %d x %d header %d cell %d want %d", width, target, header, cell, raw)
				}
				x += v.widths[i] + gridGap
			}
			for _, line := range strings.Split(g.Window(width, 3, 0, c), "\n") {
				if ansi.StringWidth(line) > width {
					t.Fatalf("width %d overflow %q", width, line)
				}
			}
		}
	}
	view := ansi.Strip(g.Window(96, 3, 0, 3))
	if !strings.Contains(view, "↓ 数") || !strings.Contains(view, "◆ id") || strings.Contains(view, "hidden") || !strings.Contains(g.Record(0, 96, false), "hidden") {
		t.Fatal(view)
	}
	g.Pin(1)
	if view := ansi.Strip(g.Window(96, 3, 0, 3)); strings.Contains(view, "hidden") || strings.Contains(view, "◆") {
		t.Fatal("pin brought back a hidden field", view)
	}
}

func TestProjectionSnapshotAndValidation(t *testing.T) {
	g := NewGrid(&db.QueryResult{Columns: []string{"id", "city"}})
	order := []Column{{Index: 1}, {Index: 0, Hidden: true}}
	g.Arrange(order)
	saved := g.Projection()
	order[0].Index = 0
	draft := g.ColumnOrder()
	draft[1].Hidden = false
	for _, invalid := range [][]Column{
		nil, {{Index: -1}, {Index: 0}}, {{Index: 0}, {Index: 0}},
		{{Index: 0, Hidden: true}, {Index: 1, Hidden: true}},
	} {
		g.Arrange(invalid)
	}
	if g.Projection() != saved || g.ColumnCount() != 1 || g.ColumnOrder()[0].Index != 1 || !g.ColumnOrder()[1].Hidden {
		t.Fatal("a draft or invalid permutation changed a saved layout")
	}
	next := NewGrid(&db.QueryResult{Columns: []string{"city", "id"}})
	next.SetProjection(saved)
	if next.Projection() != nil || next.ColumnCount() != 2 {
		t.Fatal("applied stale ordinals after a schema change")
	}
}
