package chart

import (
	"bufio"
	"fmt"
	"html/template"
	"math"

	"github.com/charmbracelet/x/ansi"
	"github.com/lealencar/lazydb/internal/render"
)

// HTML writes a responsive, printable figure. Only generated numbers enter
// attributes. A caller-provided table follows with every full label and value.
func (p *Plot) HTML(w *bufio.Writer) {
	if p == nil {
		fmt.Fprintf(w, "<p>%s</p>\n", Skipped)
		return
	}
	w.WriteString(`<figure style="margin:1rem 0;break-inside:avoid;overflow-wrap:anywhere"><figcaption dir="auto"><strong>`)
	w.WriteString(template.HTMLEscapeString(p.title()))
	w.WriteString(`</strong>`)
	if len(p.points) == 0 {
		w.WriteString(" · No rows")
	}
	if p.missing > 0 {
		fmt.Fprintf(w, " · × missing (%d)", p.missing)
	}
	w.WriteString("</figcaption>\n")
	if len(p.points) > 0 {
		p.svg(w)
	}
	w.WriteString("</figure>\n")
}

func (p *Plot) svg(w *bufio.Writer) {
	const left, span, top, height = 124, 740, 24, 220
	y := func(v float64) float64 { return top + height*(1-p.fraction(v)) }
	zero := y(0)
	w.WriteString(`<svg viewBox="0 0 930 300" width="100%" aria-hidden="true" font-family="sans-serif" font-size="15" fill="#183943">`)
	for _, tick := range []float64{p.high, p.low} {
		if math.Abs(y(tick)-zero) >= 18 {
			fmt.Fprintf(w, `<path d="M%d %.2fh%d" stroke="#b8cace"/><text x="113" y="%.2f" text-anchor="end">%.5g</text>`, left, y(tick), span, y(tick)+5, tick)
		}
	}
	fmt.Fprintf(w, `<path d="M%d %.2fh%d" stroke="#617883"/><text x="113" y="%.2f" text-anchor="end">0</text>`, left, zero, span, zero+5)
	step := float64(span) / float64(len(p.points))
	barWidth := min(70, step*.72)
	prevX, prevY := 0.0, 0.0
	every := (len(p.points) + 5) / 6
	for i, pt := range p.points {
		x := left + step*(float64(i)+.5)
		row := y(pt.value)
		if i%every == 0 {
			label := ansi.Truncate(render.Cell(pt.label), 12, "…")
			fmt.Fprintf(w, `<text x="%.2f" y="285" text-anchor="middle">%s</text>`, x, template.HTMLEscapeString(label))
		}
		if pt.missing {
			fmt.Fprintf(w, `<text x="%.2f" y="263" text-anchor="middle">×</text>`, x)
			continue
		}
		if p.spec.Kind == "bar" {
			fmt.Fprintf(w, `<rect x="%.2f" y="%.2f" width="%.2f" height="%.2f" fill="#087665"/>`, x-barWidth/2, min(row, zero), barWidth, max(1, math.Abs(row-zero)))
		} else {
			if i > 0 && !p.points[i-1].missing {
				fmt.Fprintf(w, `<path d="M%.2f %.2fL%.2f %.2f" stroke="#087665" stroke-width="2"/>`, prevX, prevY, x, row)
			}
			fmt.Fprintf(w, `<circle cx="%.2f" cy="%.2f" r="%.2f" fill="#075c53"/>`, x, row, min(4, step*.45))
			prevX, prevY = x, row
		}
	}
	w.WriteString("</svg>\n")
}
