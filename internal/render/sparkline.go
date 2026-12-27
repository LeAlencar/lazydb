package render

import (
	"fmt"
	"math"
	"math/big"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/lealencar/lazydb/internal/theme"
)

// Sparkline identifies the two source columns chosen for this grid. A new
// result or table page starts without a chart, even with the same headers.
type Sparkline struct {
	Value, Order int
	Page         int // one-based for table pages, zero for SQL results
}

const maxSparkPoints = 48

func (g Grid) sparklineFits(height int) bool {
	return g.Sparkline != nil && height >= gridHeadingRows+2+2
}

// PageRows keeps keyboard paging, the viewport and hit testing in sync.
func (g Grid) PageRows(height int) int {
	if g.sparklineFits(height) {
		height -= 2
	}
	return max(0, height-gridHeadingRows)
}

// WindowColumns returns the on-screen source indexes, including a visible pin.
func (g Grid) WindowColumns(width, col int) []int {
	return g.viewport(width, 1, 0, col).columns
}

// Bound parsing as well as the point count. Decimal comparisons and
// differences stay exact even for adjacent BIGINTs above 2^53.
func sparkNumber(s string) *big.Rat {
	if len(s) == 0 || len(s) > 64 {
		return nil
	}
	for _, c := range s {
		if (c < '0' || c > '9') && c != '.' && c != '+' && c != '-' && c != 'e' && c != 'E' {
			return nil
		}
	}
	if i := strings.IndexAny(s, "eE"); i >= 0 {
		if e, err := strconv.Atoi(s[i+1:]); err != nil || e < -324 || e > 324 {
			return nil
		}
	}
	n, _ := new(big.Rat).SetString(s)
	return n
}

func (g Grid) sparkCell(row, col int) string {
	if g.Data.IsNull(row, col) || g.Data.IsBinary(row, col) {
		return ""
	}
	return g.Data.Rows[row][col]
}

// Check the actual sample, never a draft SQL string or a guessed primary key.
// Reject ties, mixed directions and missing keys instead of reordering rows.
func (g Grid) sparkDirection(first, end int) string {
	col := g.Sparkline.Order
	numeric := col < len(g.Data.Numeric) && g.Data.Numeric[col]
	var prev *big.Rat
	var last time.Time
	var direction int
	for row := first; row < end; row++ {
		s := g.sparkCell(row, col)
		var cmp int
		if numeric {
			n := sparkNumber(s)
			if n == nil {
				return ""
			}
			if prev != nil {
				cmp = n.Cmp(prev)
			}
			prev = n
		} else {
			if len(s) > 64 {
				return ""
			}
			var t time.Time
			var err error
			// PostgreSQL can emit a space and a short UTC offset.
			for _, layout := range []string{time.DateOnly, time.DateTime, time.RFC3339Nano, time.DateTime + "Z07", time.DateTime + "Z07:00"} {
				if t, err = time.Parse(layout, s); err == nil {
					break
				}
			}
			if err != nil {
				return ""
			}
			cmp, last = t.Compare(last), t
		}
		if row > first {
			if cmp == 0 || direction != 0 && cmp != direction {
				return ""
			}
			direction = cmp
		}
	}
	if direction < 0 {
		return "desc"
	}
	return "asc"
}

// Each glyph is one row. A dash consumes a slot but contributes no value
// to the scale. Brackets mark the cursor even with colors and icons off.
func (g Grid) sparkPlot(first, end, row, width int) string {
	var points [maxSparkPoints]*big.Rat
	col := g.Sparkline.Value
	low, high, count := -1, -1, 0
	for i := range end - first {
		n := sparkNumber(g.sparkCell(first+i, col))
		if n == nil {
			continue
		}
		points[i] = n
		count++
		if low < 0 || n.Cmp(points[low]) < 0 {
			low = i
		}
		if high < 0 || n.Cmp(points[high]) > 0 {
			high = i
		}
	}
	if count < 2 {
		return "Need two numeric values"
	}
	lo, hi := g.sparkCell(first+low, col), g.sparkCell(first+high, col)
	scale := "min " + lo + "  max " + hi
	room := width - (end - first + 2) - 2
	if len(scale) > room {
		scale = lo + ".." + hi
	}
	if len(scale) > room {
		return "Widen pane for scale"
	}
	levels := []rune(theme.Symbol("▁▂▃▄▅▆▇█", "12345678"))
	span := new(big.Rat).Sub(points[high], points[low])
	var plot strings.Builder
	for i, n := range points[:end-first] {
		if first+i == row {
			plot.WriteByte('[')
		}
		if n == nil {
			plot.WriteByte('-')
		} else {
			level := 3
			if span.Sign() != 0 {
				offset := new(big.Rat).Sub(n, points[low])
				ratio, _ := offset.Quo(offset, span).Float64()
				level = int(math.Round(7 * ratio))
			}
			plot.WriteRune(levels[level])
		}
		if first+i == row {
			plot.WriteByte(']')
		}
	}
	return paint(plot.String(), theme.Active.Primary, true, true) + "  " + scale
}

func (g Grid) sparklineLines(v gridViewport, width, row int) []string {
	s := g.Sparkline
	hint := func(text string) []string {
		return []string{ansi.Truncate(text, width, theme.Symbol("…", "."))}
	}
	if !slices.Contains(v.columns, s.Value) || !slices.Contains(v.columns, s.Order) {
		return hint("Keep both columns on screen")
	}
	if s.Value == s.Order || s.Value >= len(g.Data.Numeric) || !g.Data.Numeric[s.Value] {
		return hint("Select a numeric series")
	}
	n := min(maxSparkPoints, width/2, v.end-v.start)
	if n < 2 {
		return hint("Need two visible rows")
	}
	first := max(v.start, min(row-n/2, v.end-n))
	end := first + n
	direction := g.sparkDirection(first, end)
	if direction == "" {
		return hint("Need unique ordered numbers or dates")
	}
	scope := fmt.Sprintf("rows %d-%d", first+1, end)
	switch {
	case s.Page > 0:
		scope = fmt.Sprintf("p%d %s", s.Page, scope)
	case g.Partial:
		scope += " partial"
	case g.Data.Truncated:
		scope += " truncated"
	}
	value, key := g.Data.Columns[s.Value], g.Data.Columns[s.Order]
	label := ""
	if value != "" && key != "" && len(value)+len(key) <= 128 && value != key {
		label = Cell(value) + " by " + Cell(key) + " " + direction
	}
	if label == "" || ansi.StringWidth(label)+2+len(scope) > width {
		label = fmt.Sprintf("#%d by #%d %s", s.Value+1, s.Order+1, direction)
		scope = strings.Replace(scope, "rows ", "r", 1)
	}
	if width < 24 || len(scope)+2+ansi.StringWidth(label) > width {
		return hint("Widen pane for sparkline")
	}
	return []string{paint(label+"  "+scope, theme.Active.Muted, false, true), g.sparkPlot(first, end, row, width)}
}
