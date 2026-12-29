package tui

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/theme"
	"github.com/lealencar/lazydb/internal/tui/components"
)

type planLayout struct {
	width, treeWidth, rows int
	bodyHeight             int
	hints                  []string
}

func (m Model) planLayout() planLayout {
	p := m.dialog.plan
	w := max(30, m.width-2)
	layout := planLayout{width: w, treeWidth: w}
	move := theme.Symbol("↑↓ move  ←→ fold/open", "j/k move  h/l fold/open")
	jump := "n/N scan/search"
	if p.postgres {
		jump = "n/N high"
	}
	hint := move + "  space toggle  " + jump + "  enter details  esc close"
	switch {
	case p.detail:
		layout.hints = []string{"j/k scroll  esc back  q close"}
	case ansi.StringWidth(hint) <= w:
		layout.hints = []string{hint}
	case w >= 42:
		layout.hints = []string{move + "  space toggle", jump + "  enter details  esc close"}
	default:
		layout.hints = []string{move, jump + " enter view esc"}
	}
	layout.bodyHeight = m.height - 2 - len(layout.hints) // title and estimate legend
	if p.truncated {
		layout.bodyHeight--
	}
	layout.rows = layout.bodyHeight
	if !p.detail {
		layout.rows-- // tree heading
		if w >= 96 {
			layout.treeWidth = w * 3 / 5
		} else {
			layout.rows -= min(7, max(3, layout.rows/3))
			layout.rows = min(layout.rows, len(p.visible)+1)
		}
	}
	layout.rows = max(1, layout.rows)
	return layout
}

func planWarning(s string) string {
	return lipgloss.NewStyle().Foreground(theme.Active.Warning).Bold(theme.Bold).Render(s)
}

func (m Model) planView() string {
	p, l := m.dialog.plan, m.planLayout()
	driver, legend := "SQLite", "SCAN all · SEARCH subset"
	if p.postgres {
		driver, legend = "PostgreSQL", "! high · cost includes inputs"
		if l.width >= 64 {
			legend = "! At least half the peak cost or rows · Costs include children"
		}
	}
	title := "Estimated plan"
	if m.production {
		title = "PROD " + title
	}
	position := fmt.Sprintf("%d/%d", p.cursor+1, len(p.visible))
	if m.production && len(title)+len(position)+2 > l.width {
		title = "PROD Estimate"
	}
	if l.width >= 48 {
		title += " · " + driver
		position += " visible"
	}
	lines := []string{components.Bar(m.width, components.Title(title), position), " " + components.Muted(legend)}
	if p.truncated {
		lines = append(lines, " "+planWarning("Truncated · incomplete plan"))
	}

	if p.detail {
		details := p.details(l.width)
		start := max(0, min(p.offset, len(details)-l.rows))
		if len(details) > l.rows {
			l.hints[0] = components.Across(l.width, "j/k scroll  esc back", fmt.Sprintf("%d/%d", start+1, len(details)))
		}
		lines = append(lines, planPanel(l.width, l.rows, details[start:]))
	} else {
		tree := p.treeLines(l.treeWidth, l.rows)
		if l.treeWidth < l.width {
			sideWidth := l.width - l.treeWidth - 3
			details := p.details(sideWidth)
			divider := components.Muted(theme.Symbol(" │ ", " | "))
			for i, row := range tree {
				side := ""
				if i < len(details) {
					side = details[i]
				}
				tree[i] = row + strings.Repeat(" ", max(0, l.treeWidth-ansi.StringWidth(row))) + divider + side
			}
		} else {
			tree = append(tree, p.details(l.width)...)
		}
		lines = append(lines, planPanel(l.width, l.bodyHeight, tree))
	}
	for _, hint := range l.hints {
		lines = append(lines, components.Bar(m.width, hint, ""))
	}
	return components.Surface(m.width, m.height, theme.Active.Bg, strings.Join(lines, "\n"))
}

func planPanel(width, height int, lines []string) string {
	return components.Surface(width+2, height, theme.Active.Bg, " "+strings.Join(lines[:min(height, len(lines))], "\n "))
}

func (p *planViewer) treeLines(width, rows int) []string {
	head := "  Operator"
	if p.postgres && width >= 48 {
		head = components.Across(width, head, "Total cost        Rows")
	}
	lines := []string{components.Muted(head)}
	start := max(0, min(p.cursor-rows/2, len(p.visible)-rows))
	for row := start; row < start+rows; row++ {
		line := ""
		if row < len(p.visible) {
			line = p.treeLine(p.visible[row], width, row == p.cursor)
		}
		lines = append(lines, line)
	}
	return lines
}

// Draw only the nearest levels of a deep branch. Keep the fold marker and
// operator name in view even if the full path is wider than the terminal.
func (p *planViewer) indent(i, width int) string {
	indent := ""
	for level := 0; p.nodes[i].Parent >= 0; level++ {
		if level == width/8 {
			return theme.Symbol("… ", "..") + indent
		}
		next := p.nodes[i].End
		sibling := next < len(p.nodes) && p.nodes[next].Parent == p.nodes[i].Parent
		piece := "  "
		if level == 0 {
			piece = theme.Symbol("└─", "\\-")
			if sibling {
				piece = theme.Symbol("├─", "|-")
			}
		} else if sibling {
			piece = theme.Symbol("│ ", "| ")
		}
		indent = piece + indent
		i = p.nodes[i].Parent
	}
	return indent
}

func planNumber(n json.Number, high bool) string {
	if n == "" {
		return "-"
	}
	if high {
		return "!" + n.String()
	}
	return n.String()
}

func (p *planViewer) treeLine(i, width int, selected bool) string {
	n := p.nodes[i]
	cursor, fold := "  ", "  "
	if selected {
		cursor = theme.Symbol("› ", "> ")
	}
	if p.folded[i] {
		fold = theme.Symbol("▸ ", "+ ")
	} else if n.End > i+1 {
		fold = theme.Symbol("▾ ", "- ")
	}
	label, tail := n.Name, ""
	if p.postgres {
		if rel, ok := n.Fields["Relation Name"].(string); ok {
			label += " on " + rel
		}
		if idx, ok := n.Fields["Index Name"].(string); ok {
			label += " using " + idx
		}
		switch {
		case width >= 48:
			cost := ansi.Truncate(planNumber(n.Cost, n.HighCost), 12, "…")
			rows := ansi.Truncate(planNumber(n.Rows, n.HighRows), 11, "…")
			tail = fmt.Sprintf("%12s %11s", cost, rows)
		case n.HighCost && n.HighRows:
			tail = "!cost !rows"
		case n.HighCost:
			tail = "!cost"
		case n.HighRows:
			tail = "!rows"
		}
	}
	room := width - ansi.StringWidth(tail) - 2
	line := cursor + p.indent(i, room) + fold + render.Cell(label)
	line = components.Across(width, ansi.Truncate(line, room, "…"), tail)
	if selected {
		return components.Surface(width, 1, theme.Active.Selected, components.Title(line))
	}
	if n.HighCost || n.HighRows || !p.postgres && sqliteAccess(n.Name) == "SCAN" {
		return planWarning(line)
	}
	if !p.postgres && sqliteAccess(n.Name) == "SEARCH" {
		return lipgloss.NewStyle().Foreground(theme.Active.Secondary).Render(line)
	}
	return line
}

func (p *planViewer) details(width int) []string {
	i := p.visible[p.cursor]
	n := p.nodes[i]
	title := fmt.Sprintf("Operator #%d", i+1)
	if p.folded[i] {
		title += fmt.Sprintf(" · %d hidden", n.End-i-1)
	} else if n.Parent >= 0 {
		title += fmt.Sprintf(" · parent #%d", n.Parent+1)
	}
	lines := []string{components.Title(title)}
	add := func(text string) {
		lines = append(lines, strings.Split(ansi.Wrap(render.Cell(text), width, ""), "\n")...)
	}
	add(n.Name)
	if p.postgres {
		cost, rows := "Total cost "+planNumber(n.Cost, n.HighCost), "Rows "+planNumber(n.Rows, n.HighRows)
		if len(cost)+len(rows)+3 <= width {
			add(cost + "   " + rows)
		} else {
			add(cost)
			add(rows)
		}
	} else {
		switch sqliteAccess(n.Name) {
		case "SCAN":
			add("Full scan")
		case "SEARCH":
			add("Index or key search")
		}
	}
	for _, key := range slices.Sorted(maps.Keys(n.Fields)) {
		if p.postgres && (key == "Plan Rows" || key == "Total Cost") {
			continue
		}
		text, ok := n.Fields[key].(string)
		if !ok {
			raw, _ := json.Marshal(n.Fields[key])
			text = string(raw)
		}
		add(key + "  " + text)
	}
	return lines
}
