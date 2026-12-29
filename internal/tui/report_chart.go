package tui

import (
	"strings"

	"github.com/lealencar/lazydb/internal/chart"
	"github.com/lealencar/lazydb/internal/tui/components"
)

// The only chart input is the already masked sample. Validate the selected
// measure and label against real result metadata, including mixed SQLite cells.
type reportChart struct {
	plot      *chart.Plot
	kind      string
	x, offset int
}

func (r *reportFlow) sampleChart(kind string, start int) *reportChart {
	data := r.sample.Data
	_, y := r.sample.Cursor()
	if r.sample.Detail() || data == nil || y >= len(data.Numeric) || !data.Numeric[y] {
		return nil
	}
	for i := range data.Rows {
		if data.IsNull(i, y) {
			continue
		}
		for j := range data.Columns {
			x := (start + j) % len(data.Columns)
			spec := chart.Spec{Kind: kind, X: data.Columns[x], Y: data.Columns[y]}
			if plot, err := chart.New(spec, data); err == nil {
				return &reportChart{plot: plot, kind: kind, x: x}
			}
		}
		break
	}
	return nil
}

func (c *reportChart) lines(width int) []string {
	return strings.Split(strings.TrimSuffix(c.plot.Terminal(width), "\n"), "\n")
}

func (r *reportFlow) chartInput(key string, width, height int) {
	c := r.chart
	switch key {
	case "c":
		if c.kind == "bar" {
			r.chart = r.sampleChart("line", c.x)
		} else {
			r.chart = nil
		}
	case "x":
		r.chart = r.sampleChart(c.kind, c.x+1)
	case "up", "down", "pgup", "pgdown", "home", "end":
		last := max(0, len(c.lines(width))-height)
		switch key {
		case "up":
			c.offset--
		case "down":
			c.offset++
		case "pgup":
			c.offset -= height
		case "pgdown":
			c.offset += height
		case "home":
			c.offset = 0
		case "end":
			c.offset = last
		}
		c.offset = max(0, min(last, c.offset))
	}
}

func (c *reportChart) view(width, height int) []string {
	lines := c.lines(width)
	start := max(0, min(c.offset, len(lines)-height))
	lines = lines[start:min(start+height, len(lines))]
	for len(lines) < height {
		lines = append(lines, "")
	}
	next := "line"
	if c.kind == "line" {
		next = "grid"
	}
	return append(lines, components.Muted("↑↓ scroll  x change label"), components.Title("c "+next+"  esc grid"))
}
