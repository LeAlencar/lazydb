package tui

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/rowdata"
	"github.com/lealencar/lazydb/internal/theme"
	"github.com/lealencar/lazydb/internal/tui/components"
)

func distinctLabel(s rowdata.ColumnProfile) string {
	if s.DistinctLimited {
		return "n/a"
	}
	return strconv.Itoa(s.Distinct)
}

// Infer the type from the nonempty cells in this sample.
func typeHint(s rowdata.ColumnProfile) string {
	switch {
	case s.Rows == 0:
		return "-"
	case s.Nulls == s.Rows:
		return "NULL"
	case s.Binary > 0 && s.Binary+s.Nulls == s.Rows:
		return "binary"
	case s.Binary > 0 || s.Numeric > 0 && s.Invalid > 0:
		return "mixed"
	case s.Numeric > 0:
		return "number"
	case s.Invalid > 0:
		return "text"
	default:
		return "empty"
	}
}

func peakCount(bins []rowdata.Bin) int {
	peak := 0
	for _, b := range bins {
		peak = max(peak, b.Count)
	}
	return peak
}

func miniHistogram(bins []rowdata.Bin) string {
	levels := []rune(theme.Symbol("·▁▂▃▄▅▆▇█", "-.:=+*#%@"))
	peak := peakCount(bins)
	var plot strings.Builder
	for _, b := range bins {
		plot.WriteRune(levels[(b.Count*8+peak-1)/peak])
	}
	return plot.String()
}

func histogramLines(bins []rowdata.Bin) []string {
	if len(bins) == 0 {
		return nil
	}
	lines := []string{"", components.Title("Histogram · numeric only")}
	peak := peakCount(bins)
	for i, b := range bins {
		end := ")"
		if i == len(bins)-1 {
			end = "]"
		}
		bar := strings.Repeat(theme.Symbol("█", "#"), (b.Count*8+peak-1)/peak)
		lines = append(lines, fmt.Sprintf("%4d %-8s [%s, %s%s", b.Count, bar, b.Lower, b.Upper, end))
	}
	return lines
}

func overviewLine(width int, label, tail string) string {
	room := width - ansi.StringWidth(tail)
	label = ansi.Truncate(label, room, "…")
	return label + strings.Repeat(" ", max(0, room-ansi.StringWidth(label))) + tail
}

func (m Model) overviewView() string {
	d := m.dialog
	p, o := d.profile, d.profile.overview
	// Never paint the source grid or SQL behind a sample. They can contain
	// large cells or values covered by a draft export mask.
	background := components.Surface(m.width, m.height, theme.Active.Bg, "")
	if o.detail {
		return m.renderDialog(d, background)
	}
	width, _, compact := m.overviewSize()
	title := "Sample overview"
	if m.production {
		title = "PROD " + title
	}
	pos := fmt.Sprintf("%d/%d", o.cursor+1, o.count)
	if len(title)+len(pos)+2 > width {
		title = strings.Replace(title, "Sample overview", "Overview", 1)
	}
	if !compact {
		pos += " visible"
	}
	body := []string{components.Across(width, components.Title(title), components.Muted(pos))}
	body = append(body, p.header(width)...)
	const metrics = " %-6s %8s %4s %5s  %-9s"
	if !compact {
		heading := fmt.Sprintf(metrics, "Type", "Distinct", "NULL", "Empty", "Histogram")
		body = append(body, components.Muted(overviewLine(width, "  Column", heading)))
	}
	for i, c := range o.page {
		selected := o.first+i == o.cursor
		mark := "  "
		if selected {
			mark = theme.Symbol("› ", "> ")
		}
		label := fmt.Sprintf("%s#%d ", mark, c.index+1)
		line, extra := label+"[masked]", ""
		if c.stats != nil {
			name := render.Cell(fmt.Sprintf("%.128s", d.data.Columns[c.index]))
			if name == "" {
				name = "(unnamed)"
			}
			label += name
			s := c.summary
			kind, distinct, plot := typeHint(s), distinctLabel(s), miniHistogram(s.Histogram)
			if compact {
				tail := strings.TrimRight(fmt.Sprintf(" %-6s %s", kind, plot), " ")
				line = overviewLine(width, label, tail)
				extra = fmt.Sprintf("Distinct %s NULL %d Empty %d", distinct, s.Nulls, s.Empty)
				if len(extra) > width {
					extra = strings.Replace(extra, "Distinct", "D", 1)
				}
			} else {
				tail := fmt.Sprintf(metrics, kind, distinct, strconv.Itoa(s.Nulls), strconv.Itoa(s.Empty), plot)
				line = overviewLine(width, label, tail)
			}
		}
		if selected {
			line = components.Title(line)
		}
		body = append(body, line)
		if compact {
			body = append(body, components.Muted(extra))
		}
	}
	hint := theme.Symbol("↑↓ select", "up/down select") + "   pgup/pgdn   enter detail   esc close"
	if p.partial {
		hint = "j/k move   enter detail   ^X cancel   esc close"
	}
	if ansi.StringWidth(hint) > width {
		hint = "j/k  enter view  esc close"
		if p.partial {
			hint = "j/k enter ^X cancel esc"
		}
	}
	body = append(body, components.Muted(hint))
	w, h := width+4, len(body)+2
	return overlay(background, components.Panel(w, h, true, strings.Join(body, "\n")), m.width, m.height, w, h)
}
