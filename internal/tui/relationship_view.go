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
	if p.diagram {
		title = components.Title("Relationship diagram")
	}
	name := render.Cell(p.center.String())
	root := render.Cell(m.tableview.Schema() + "." + m.tableview.TableName())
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
	} else if p.diagram {
		width = min(150, m.width-6)
		lines = p.diagramLines(width, m.height-4, title, root)
	} else {
		position := fmt.Sprintf("%d/%d", p.row+1, len(links))
		lines = append(lines, components.Across(width, title, components.Muted(position)))
		lines = append(lines, p.scope(width, root))
		hints := []string{theme.Symbol("↑↓  → explore  ← back", "jk  l explore  h back") + "  d diagram  i key  enter open  esc close"}
		if compact {
			lines = append(lines, components.Title(name))
			hints = []string{theme.Symbol("↑↓ → explore ← back  i key", "jk l explore h back  i key"), "enter open   esc close"}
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
	sep := theme.Symbol(" · ", " / ")
	scope := fmt.Sprintf("Up to %d hops%s%d table", catalog.RelationshipDepth, sep, len(p.graph.Links))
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
		warning := lipgloss.NewStyle().Foreground(theme.Active.Warning).Render(strings.Join(warnings, sep))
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

func relationshipTag(edge catalog.Relationship) string {
	if edge.From == edge.To {
		return "self"
	}
	if edge.Cycle {
		return "cycle"
	}
	return ""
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
	tag := relationshipTag(edge)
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
	header := ansi.Truncate(label+theme.Symbol(" · ", " / ")+render.Cell(edge.Key), width-len(paging)-2, theme.Symbol("…", "~"))
	lines := []string{components.Across(width, components.Title(header), components.Muted(paging))}
	if edge.Incomplete {
		lines = append(lines, "Incomplete column pairs")
	} else {
		first := min(p.pair, max(0, len(edge.Columns)-rows))
		for i := first; i < min(first+rows, len(edge.Columns)); i++ {
			line := relationshipPair(width, edge, edge.Columns[i], edge.Targets[i])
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

func relationshipPair(width int, edge catalog.Relationship, from, to string) string {
	left, right := render.Cell(from), render.Cell(to)
	space := width - 3
	tail := theme.Symbol("…", "~")
	left = ansi.Truncate(left, max(space/2, space-ansi.StringWidth(right)), tail)
	right = ansi.Truncate(right, space-ansi.StringWidth(left), tail)
	return left + " " + relationshipArrow(edge) + " " + right
}

// The standard dialog wraps long identifiers and scrolls independently of
// the graph. Show the declaring table first regardless of traversal order.
func relationshipInspector(edge catalog.Relationship) *dialog {
	child, parent := edge.From, edge.To
	columns, targets := edge.Columns, edge.Targets
	if edge.Reverse {
		child, parent = parent, child
		columns, targets = targets, columns
	}
	lines := []string{
		"Key         " + render.Cell(edge.Key),
		"Table       " + render.Cell(child.String()),
		"References  " + render.Cell(parent.String()),
		"",
	}
	if edge.Incomplete {
		lines = append(lines, "Incomplete column pairs")
	} else {
		for i, column := range columns {
			lines = append(lines, render.Cell(column)+theme.Symbol(" → ", " > ")+render.Cell(targets[i]))
		}
	}
	return &dialog{title: "Foreign key", lines: lines}
}
