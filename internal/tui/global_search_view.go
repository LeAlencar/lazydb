package tui

import (
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/theme"
	"github.com/lealencar/lazydb/internal/tui/components"
)

func (m Model) globalRows() int {
	if m.width < 64 {
		return max(1, (m.height-8)/2)
	}
	return max(1, m.height-8)
}

// A full screen keeps row data, editor contents and connection details out
// of search, even at the minimum terminal size.
func (m Model) globalSearchView() string {
	p, w := m.picker, m.width-4
	g := p.global
	position := fmt.Sprintf("%d/%d", min(p.row+1, len(g.hits)), len(g.hits))
	if g.truncated {
		position += "+"
	}
	context := fmt.Sprintf("Tab %d  %s", m.current+1, render.Cell(m.searchLabel()))
	input := ansi.TruncateLeft(p.filter, max(0, ansi.StringWidth(p.filter)-w+4), "…")
	input += components.Title(theme.Symbol("▏", "_"))
	if p.filter == "" {
		input += components.Muted("Name or type:term")
	}
	i, _ := splitGlobalTerm(p.filter)
	kinds := append([]string{"all"}, globalKinds[1:]...)
	kinds[i] = "[" + kinds[i] + "]"
	filters := strings.Join(kinds, "  ")
	if ansi.StringWidth(filters) > w {
		filters = kinds[i] + "  tab change type"
	}
	lines := []string{
		components.Across(w, components.Title(p.title), position),
		components.Muted(context),
		components.Title("/ ") + input,
		components.Muted(filters),
	}
	rows := m.globalRows()
	start := max(0, min(p.row-rows/2, len(g.hits)-rows))
	for j := range rows {
		line, source := "", ""
		if n := start + j; n < len(g.hits) {
			h := g.hits[n]
			line = h.line(w, n == p.row)
			source = render.Cell(h.source)
		} else if j == 0 {
			line = "No matches"
			if p.loading {
				line = "Searching…"
				if g.loadColumns {
					line = "Loading columns…"
				}
			}
		}
		lines = append(lines, line)
		if m.width < 64 {
			lines = append(lines, components.Muted("  "+source))
		}
	}
	for len(lines) < m.height-4 {
		lines = append(lines, "")
	}
	action := "select"
	if len(g.hits) != 0 {
		action = m.globalAction(g.hits[p.row])
	}
	note := ""
	switch {
	case p.note != "":
		note = p.note
	case g.partial:
		note = "Timed out · partial results"
	case m.running&schemaWork != 0:
		note = "Catalog loading…"
	case g.warning != "":
		note = g.warning
	case g.missingColumns && g.loadColumns:
		note = "Partial columns · limit 100"
	case g.missingColumns:
		note = "Cached columns · ^L load"
	case g.truncated:
		note = "First 100 · refine search"
	}
	hint := "up/down move   tab type   ctrl+u clear   enter " + action + "   esc close"
	if ansi.StringWidth(hint) > w {
		hint = "enter " + action + "   esc close"
	}
	lines = append(lines, components.Muted(note), hint)
	return components.Panel(m.width, m.height, true, strings.Join(lines, "\n"))
}

func (h globalHit) line(w int, selected bool) string {
	lead := "  "
	if selected {
		lead = theme.Symbol("› ", "> ")
	}
	badge := "[" + h.kind + "]"
	name, source := render.Cell(h.name), render.Cell(h.source)
	line := lead + badge + " " + name
	if w >= 60 {
		room := w - 14
		right := min(ansi.StringWidth(source), max(room/2, room-ansi.StringWidth(name)))
		line = lead + fmt.Sprintf("%-10s", badge) + components.Across(w-12, ansi.Truncate(name, room-right, "…"), ansi.Truncate(source, right, "…"))
	}
	style := lipgloss.NewStyle().Foreground(theme.Active.Fg)
	if selected {
		style = style.Bold(theme.Bold).Background(theme.Active.Selected)
	}
	return style.Render(line)
}

func (m Model) globalAction(h globalHit) string {
	switch h.kind {
	case "profile":
		return "highlight"
	case "client":
		return "browse"
	case "buffer":
		return "switch"
	case "query":
		if h.bookmark != nil {
			return "review"
		}
		if h.client != "" && (h.client != m.clientName || m.pinned(m.workspace)) {
			return "browse"
		}
		return "insert"
	case "report":
		if h.client != "" {
			return "describe"
		}
		return "review"
	}
	return "open"
}
