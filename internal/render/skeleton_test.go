package render

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/lealencar/lazydb/internal/db"
)

func TestSkeletonMatchesGrid(t *testing.T) {
	g := NewGrid(&db.QueryResult{
		Columns: []string{"customer", "id", "delivery_address", "配送先", "total"},
		Numeric: []bool{false, true, false, false, true},
		Rows:    [][]string{{"Private", "1008", "Very long delivery address", "沖縄", "123.45"}},
	})
	g.Pin(1)
	g.SetSort(4, true)
	for _, width := range []int{1, 8, 17, 18, 22, 31, 59, 110} {
		view := g.Skeleton(width, 6, 4)
		lines := strings.Split(ansi.Strip(view), "\n")
		if len(lines) != 6 || view != g.Skeleton(width, 6, 4) || lines[0] != ansi.Strip(g.PassiveWindow(width, 1, 0, 4)) {
			t.Fatalf("unstable layout or header at width %d:\n%s", width, view)
		}
		for _, line := range lines[1:] {
			if ansi.StringWidth(line) > width || strings.Trim(line, " ░") != "" {
				t.Fatalf("overflow or data at width %d: %q", width, line)
			}
			cells := []rune(line)
			for x, r := range cells {
				c, ok := g.HeaderAt(x, width, 4)
				if !ok {
					if r != ' ' {
						t.Errorf("bar in gutter or gap at %d: %q", x, line)
					}
					continue
				}
				// Bars meet the same edge as the column's values.
				edge := x - 1
				if g.Data.Numeric[c] {
					edge = x + 1
				}
				if adjacent, inside := g.HeaderAt(edge, width, 4); (!inside || adjacent != c) && r == ' ' {
					t.Errorf("misaligned column %d at %d: %q", c, x, line)
				}
			}
		}
	}
}
