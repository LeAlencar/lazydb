package tui

import (
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/lealencar/lazydb/internal/catalog"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/theme"
	"github.com/lealencar/lazydb/internal/tui/components"
)

func (m Model) relationshipView(background string) string {
	p := m.picker.relationships
	links := p.graph.Links[p.center]
	width := min(96, m.width-6)
	compact := width < 62
	title := components.Title(m.picker.title)
	name := render.Cell(p.center.String())
	var lines []string
	if len(links) == 0 || m.picker.note != "" {
		message := "No visible foreign keys"
		switch {
		case m.picker.loading:
			message = "Reading foreign keys…"
		case m.picker.note != "":
			message = m.picker.note
		case p.graph.Partial:
			message = "Incomplete metadata"
		}
		lines = []string{title, name, "", components.Muted(message), "", components.Muted("esc close")}
	} else {
		position := fmt.Sprintf("%d/%d", p.row+1, len(links))
		lines = append(lines, components.Across(width, title, components.Muted(position)))
		root := render.Cell(m.tableview.Schema() + "." + m.tableview.TableName())
		lines = append(lines, p.scope(width, root))
		hints := []string{"↑↓ select   → explore   ← back   enter open table   esc close"}
		if compact {
			lines = append(lines, components.Title(name))
			hints = []string{"↑↓ pick  → explore  ← back", "enter open   esc close"}
		}
		// Reserve the controls and at least one pair even at 32 × 12.
		room := m.height - 4 - len(lines) - len(hints) - 1
		pairs := 1
		for _, edge := range links {
			pairs = max(pairs, min(len(edge.Columns), 4, room/2))
		}
		rows := min(room-pairs, max(3, min(9, len(links))))
		start := max(0, min(p.row-rows/2, len(links)-rows))
		padding := max(0, (rows-len(links))/2)
		for i := 0; i < rows; i++ {
			index := start + i - padding
			line := ""
			if index >= 0 && index < len(links) {
				line = p.branch(width, name, index, compact)
			}
			lines = append(lines, line)
		}
		lines = append(lines, p.details(width, pairs)...)
		for _, hint := range hints {
			lines = append(lines, components.Muted(hint))
		}
	}
	w, h := width+4, len(lines)+2
	return overlay(background, components.Panel(w, h, true, strings.Join(lines, "\n")), m.width, m.height, w, h)
}

func (p *relationshipMap) scope(width int, root string) string {
	scope := fmt.Sprintf("Up to %d hops · %d table", catalog.RelationshipDepth, len(p.graph.Links))
	if len(p.graph.Links) != 1 {
		scope += "s"
	}
	var warnings []string
	if p.graph.Partial {
		warnings = append(warnings, "Incomplete")
	}
	if p.graph.Truncated {
		warnings = append(warnings, "Limited")
	}
	if len(warnings) > 0 {
		warning := lipgloss.NewStyle().Foreground(theme.Active.Warning).Render(strings.Join(warnings, " · "))
		return components.Across(width, warning, components.Muted(scope))
	}
	return components.Across(width, components.Muted(scope), components.Muted("Root  "+root))
}

func relationshipArrow(edge catalog.Relationship) string {
	if edge.Reverse {
		return theme.Symbol("←", "<")
	}
	return theme.Symbol("→", ">")
}

// The highlighted branch meets the current table. Incoming arrows always
// point toward it. In list mode the table is a heading above the branches.
func (p *relationshipMap) branch(width int, name string, i int, compact bool) string {
	links := p.graph.Links[p.center]
	edge := links[i]
	lead := "  "
	if i == p.row {
		lead = theme.Symbol("› ", "* ")
	}
	if !compact {
		n := width / 3
		lead = strings.Repeat(" ", n+1)
		joint, selected := "├", "┼"
		switch {
		case len(links) == 1:
			joint, selected = "─", "─"
		case i == 0:
			joint, selected = "┌", "┬"
		case i == len(links)-1:
			joint, selected = "└", "┴"
		}
		if i == p.row {
			label := ansi.Truncate(name, n-1, "…")
			lead = strings.Repeat(" ", n-ansi.StringWidth(label)-1) + label + " " + theme.Symbol("─", "-")
			joint = selected
		}
		lead += theme.Symbol(joint+"──", "+--")
	}
	tag := ""
	switch {
	case edge.From == edge.To:
		tag = "self"
	case edge.Cycle:
		tag = "cycle"
	}
	lead += relationshipArrow(edge) + " "
	target := ansi.Truncate(render.Cell(edge.To.String()), width-ansi.StringWidth(lead)-len(tag)-2, "…")
	detail := tag
	if !compact {
		room := width - ansi.StringWidth(lead+target) - 2
		if room > len(tag)+2 {
			detail = ansi.Truncate(strings.TrimSpace(tag+"  "+render.Cell(edge.Key)), room, "…")
		}
	}
	line := components.Across(width, lead+target, detail)
	if i == p.row {
		return components.Surface(width, 1, theme.Active.Selected, components.Title(line))
	}
	return components.Muted(line)
}

func (p *relationshipMap) details(width, rows int) []string {
	edge := p.graph.Links[p.center][p.row]
	label := "Outgoing"
	if edge.Reverse {
		label = "Incoming"
	}
	paging := ""
	if !edge.Incomplete && len(edge.Columns) > 1 {
		paging = fmt.Sprintf("tab %d/%d", p.pair+1, len(edge.Columns))
	}
	header := ansi.Truncate(label+" · "+render.Cell(edge.Key), width-len(paging)-2, "…")
	lines := []string{components.Across(width, components.Title(header), components.Muted(paging))}
	if edge.Incomplete {
		lines = append(lines, "Incomplete column pairs")
	} else {
		first := min(p.pair, max(0, len(edge.Columns)-rows))
		for i := first; i < min(first+rows, len(edge.Columns)); i++ {
			left, right := render.Cell(edge.Columns[i]), render.Cell(edge.Targets[i])
			space := width - 3
			left = ansi.Truncate(left, max(space/2, space-ansi.StringWidth(right)), "…")
			right = ansi.Truncate(right, space-ansi.StringWidth(left), "…")
			line := left + " " + relationshipArrow(edge) + " " + right
			if i == p.pair && len(edge.Columns) > 1 {
				line = components.Title(line)
			}
			lines = append(lines, line)
		}
	}
	for len(lines) <= rows {
		lines = append(lines, "")
	}
	return lines
}
