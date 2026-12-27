package render

import (
	"strings"

	"github.com/lealencar/lazydb/internal/theme"
)

// Skeleton draws an inert grid using the measured page or just its headings.
// While even the column list is pending, use a few representative widths.
func (g Grid) Skeleton(width, height, col int) string {
	if width < 1 || height < 1 {
		return ""
	}
	known := len(g.widths) > 0
	if !known {
		g = Grid{widths: []int{5, 14, 9, 12, 8, 16, 10, 7}, pinned: -1, sorted: -1}
		col = 0
	}
	v := g.columnViewport(width, col)
	gutter, gap := strings.Repeat(" ", v.gutter), strings.Repeat(" ", gridGap)
	lines := make([]string, height)
	cells := make([]string, len(v.widths))
	// Vary lengths by position only, so unrelated repaints never move a bar.
	lengths := [...]int{7, 5, 8, 6, 4}
	for row := range lines {
		if row == 0 && known {
			lines[row] = g.PassiveWindow(width, gridHeadingRows, 0, col)
			continue
		}
		bar, color := theme.Symbol("░", "-"), theme.Active.Border
		if row == 0 {
			bar, color = theme.Symbol("▒", "="), theme.Active.Muted
		}
		for i, w := range v.widths {
			c := v.columns[i]
			n := max(1, w*lengths[(row+2*c)%len(lengths)]/10)
			right := known && c < len(g.Data.Numeric) && g.Data.Numeric[c]
			cells[i] = pad(strings.Repeat(bar, n), w, right)
		}
		lines[row] = paint(gutter+strings.Join(cells, gap), color, false, true)
	}
	return strings.Join(lines, "\n")
}
