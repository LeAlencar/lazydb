package chart

import (
	"fmt"
	"math"
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/lealencar/lazydb/internal/render"
)

func (p *Plot) Terminal(width int) string {
	width = max(1, min(width, 160))
	var out strings.Builder
	line := func(s string) {
		out.WriteString(ansi.Truncate(render.Cell(s), width, "…"))
		out.WriteByte('\n')
	}
	for part := range strings.SplitSeq(ansi.Hardwrap(render.Cell(p.title()), width, true), "\n") {
		line(part)
	}
	if len(p.points) == 0 {
		line("No rows")
		return out.String()
	}
	if p.spec.Kind == "line" && width >= 12 {
		// Split long series into panels instead of sampling away missing values
		// or peaks. Keep the same vertical scale across panels.
		line(fmt.Sprintf("Scale %.5g to %.5g", p.low, p.high))
		for start := 0; start < len(p.points); {
			end := min(len(p.points), start+1+(width-1)/3)
			line(fmt.Sprintf("Rows %d–%d", start+1, end))
			p.linePanel(p.points[start:end], width, line)
			start = end
		}
	}
	labelWidth, valueWidth := 0, 0
	for _, pt := range p.points {
		labelWidth = max(labelWidth, ansi.StringWidth(render.Cell(pt.label)))
		valueWidth = max(valueWidth, len(pt.text))
	}
	labelWidth = min(labelWidth, width/3)
	space := width - labelWidth - valueWidth - 2
	for i, pt := range p.points {
		label := render.Cell(pt.label)
		if p.spec.Kind == "line" || space < 4 {
			prefix := ""
			if p.spec.Kind == "line" && width >= 12 {
				prefix = fmt.Sprintf("%d  ", i+1)
			}
			if ansi.StringWidth(prefix+label)+len(pt.text)+2 > width {
				line(prefix + label)
				line(pt.text)
			} else {
				line(prefix + label + "  " + pt.text)
			}
			continue
		}
		label = ansi.Truncate(label, labelWidth, "…")
		label += strings.Repeat(" ", labelWidth-ansi.StringWidth(label))
		line(fmt.Sprintf("%s %s %*s", label, p.bar(pt, space), valueWidth, pt.text))
	}
	return out.String()
}

func (p *Plot) bar(pt point, width int) string {
	pos := func(v float64) int { return int(math.Round(p.fraction(v) * float64(width-1))) }
	zero, end := pos(0), pos(pt.value)
	cells := []rune(strings.Repeat(" ", width))
	cells[zero] = '│'
	if pt.missing {
		cells[zero] = '×'
	} else if end == zero {
		cells[zero] = '●'
	} else {
		for i := min(end, zero); i <= max(end, zero); i++ {
			if i != zero {
				cells[i] = '█'
			}
		}
	}
	return string(cells)
}

func (p *Plot) linePanel(points []point, width int, line func(string)) {
	const height = 9
	y := func(v float64) int { return int(math.Round((1 - p.fraction(v)) * (height - 1))) }
	grid := make([][]rune, height)
	for i := range grid {
		fill := " "
		if i == y(0) {
			fill = "┄"
		}
		grid[i] = []rune(strings.Repeat(fill, width))
	}
	px, py := 0, 0
	for i, pt := range points {
		x := i * (width - 1) / max(1, len(points)-1)
		if pt.missing {
			grid[y(0)][x] = '×'
			continue
		}
		row := y(pt.value)
		if i > 0 && !points[i-1].missing {
			steps := max(x-px, py-row, row-py)
			mark := '╲'
			if row < py {
				mark = '╱'
			}
			previous := py
			for j := 1; j < steps; j++ {
				t := float64(j) / float64(steps)
				col := px + int(math.Round(float64(x-px)*t))
				r := py + int(math.Round(float64(row-py)*t))
				if r == previous {
					grid[r][col] = '─'
				} else {
					grid[r][col] = mark
				}
				previous = r
			}
		}
		grid[row][x] = '●'
		px, py = x, row
	}
	for _, row := range grid {
		line(strings.TrimRight(string(row), " "))
	}
}
