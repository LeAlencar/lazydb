package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/lealencar/lazydb/internal/catalog"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/theme"
	"github.com/lealencar/lazydb/internal/tui/components"
)

// Each box except the first is reached by exactly one selectable constraint.
// The arrow joins the two column cells on line top+1.
type diagramBox struct {
	edge                    catalog.Relationship
	row, depth, top, bottom int
}

type diagramLayout struct {
	boxes                     []diagramBox
	selected, columns, height int
}

func (p *relationshipMap) layoutDiagram() diagramLayout {
	// Expand tables breadth first so a shorter path wins over a detour.
	// Keep repeated destinations as leaves (including self-references).
	// The graph indexes a key at both ends, so skip its second visit,
	// but keep every parallel key even when their column names match.
	type node struct {
		box      diagramBox
		children []*node
	}
	root := &node{}
	root.box.edge.To = p.anchor
	queue := []*node{root}
	seen := map[catalog.Name]bool{p.anchor: true}
	done := make(map[catalog.Name]bool)
	for i := 0; i < len(queue); i++ {
		n := queue[i]
		for row, edge := range p.graph.Links[n.box.edge.To] {
			if done[edge.To] {
				continue
			}
			child := &node{box: diagramBox{edge: edge, row: row, depth: n.box.depth + 1}}
			n.children = append(n.children, child)
			if !seen[edge.To] {
				queue = append(queue, child)
				seen[edge.To] = true
			}
		}
		done[n.box.edge.To] = true
	}

	// Stack sibling subtrees without crossing connectors. A table's first
	// branch fits directly below its own incoming column. Walk in screen
	// order so the keyboard cursor follows the arrows from top to bottom.
	var d diagramLayout
	var place func(*node, int)
	place = func(n *node, top int) {
		box := n.box
		box.top, box.bottom = top, top+2
		index := len(d.boxes)
		if box.edge.From == p.center && box.row == p.row {
			d.selected = index
		}
		d.boxes = append(d.boxes, box)
		d.columns = max(d.columns, box.depth+1)
		d.height = max(d.height, box.bottom+1)
		next := top
		if index != 0 {
			next++
		}
		for _, child := range n.children {
			place(child, next)
			d.boxes[index].bottom = next + 2
			next = d.height
		}
	}
	place(root, 0)
	return d
}

func diagramRoom(width, height int) (rows int, compact bool) {
	// Reserve two header rows, three inspector rows, two control rows and
	// two gaps. The compact list uses two lines per key instead of boxes.
	if width < 62 || height < 12 {
		return max(1, (height-6)/2), true
	}
	return height - 9, false
}

func (p *relationshipMap) moveDiagram(key string, width, height int) bool {
	switch key {
	case "up", "k", "down", "j", "home", "g", "end", "G", "pgup", "pgdown":
	default:
		return false
	}
	d := p.layoutDiagram()
	i := d.selected
	switch key {
	case "up", "k":
		i--
	case "down", "j":
		i++
	case "home", "g":
		i = 1
	case "end", "G":
		i = len(d.boxes) - 1
	case "pgup", "pgdown":
		rows, compact := diagramRoom(width-6, height-4)
		line := func(index int) int {
			if compact {
				return index
			}
			return d.boxes[index].top
		}
		start := line(i)
		if key == "pgup" {
			for i > 1 && line(i) > start-rows {
				i--
			}
		} else {
			for i+1 < len(d.boxes) && line(i) < start+rows {
				i++
			}
		}
	}
	i = min(len(d.boxes)-1, max(1, i))
	if i != d.selected {
		box := d.boxes[i]
		p.center, p.row, p.pair = box.edge.From, box.row, 0
	}
	return true
}

func (p *relationshipMap) diagramLines(width, height int, title, root string) []string {
	d := p.layoutDiagram()
	position := fmt.Sprintf("%d/%d", d.selected, len(d.boxes)-1)
	if ansi.StringWidth(title)+2+len(position) > width {
		title = components.Title("Diagram")
	}
	lines := []string{components.Across(width, title, components.Muted(position)), p.scope(width, root)}
	rows, compact := diagramRoom(width, height)
	hints := []string{theme.Symbol("↑↓ select   → center   ← back", "jk select   l center   h back") + "   pgup/dn scroll",
		"i inspect   tab pair   d map   enter open table   esc close"}
	if compact {
		// Keep both endpoints legible even at 32x12.
		rows = min(rows, len(d.boxes)-1)
		first := max(1, min(d.selected-rows/2, len(d.boxes)-rows))
		for i := first; i < first+rows; i++ {
			edge := d.boxes[i].edge
			tag := relationshipTag(edge)
			from := ansi.Truncate(render.Cell(edge.From.String()), width-len(tag)-4, theme.Symbol("…", "~"))
			to := relationshipArrow(edge) + " " + ansi.Truncate(render.Cell(edge.To.String()), width-4, theme.Symbol("…", "~"))
			if i == d.selected {
				from = components.Across(width, theme.Symbol("› ", "* ")+from, tag)
				lines = append(lines, components.Title(from), components.Surface(width, 1, theme.Active.Selected, "  "+to))
			} else {
				lines = append(lines, components.Muted(components.Across(width, "  "+from, tag)), components.Muted("  "+to))
			}
		}
		hints = []string{theme.Symbol("↑↓  → center ← back  i key", "jk  l center h back  i key"), "d map enter open esc close"}
	} else {
		lines = append(lines, d.draw(width, min(rows, d.height), p.pair)...)
		edge := d.boxes[d.selected].edge
		tag := relationshipTag(edge)
		label := relationshipPair(width-len(tag)-2, edge, edge.From.String(), edge.To.String())
		lines = append(lines, components.Across(width, components.Title(label), tag))
	}
	lines = append(lines, p.details(width, 1)...)
	for _, hint := range hints {
		lines = append(lines, components.Muted(hint))
	}
	return lines
}

// Draw a viewport in terminal cells. Follow the selected arrow across deep
// branches, keeping its two endpoints together even after a resize.
func (d diagramLayout) draw(width, rows, pair int) []string {
	const gap = 4
	selected := d.boxes[d.selected]
	columns := min(d.columns, (width+gap)/(18+gap))
	left := max(0, selected.depth+1-columns)
	top := max(0, min(selected.top+1-rows/2, d.height-rows))
	w := (width+gap)/columns - gap
	blank := strings.Repeat(" ", w)
	gutter := strings.Repeat(" ", gap)
	cells := make([][]string, rows)
	for y := range cells {
		cells[y] = make([]string, columns*2-1)
		for i := range cells[y] {
			if i%2 == 0 {
				cells[y][i] = blank
			} else {
				cells[y][i] = gutter
			}
		}
	}
	bar := theme.Symbol("│", "|")
	dash := theme.Symbol("─", "-")
	tail := theme.Symbol("…", "~")
	field := func(s string) string {
		label := ansi.Truncate(render.Cell(s), w-4, tail)
		return " " + label + strings.Repeat(" ", w-3-ansi.StringWidth(label))
	}
	// Use the margins for scroll cues. Don't show a dangling header for a
	// branch whose arrow is below the viewport.
	lines := make([]string, rows+2)
	for i, box := range d.boxes {
		y := box.top + 1 - top
		if y >= rows {
			lines[rows+1] = components.Muted(theme.Symbol("↓ ", "v ") + "More below")
			break
		}
		if i > 0 && y < 0 {
			lines[0] = components.Muted(theme.Symbol("↑ ", "^ ") + "More above")
		}
		x := 2 * (box.depth - left)
		if x < 0 || x >= columns*2 || box.bottom < top {
			continue
		}
		for line := max(top, box.top); line <= min(top+rows-1, box.bottom); line++ {
			switch line {
			case box.top:
				label := ansi.Truncate(render.Cell(box.edge.To.String()), w-5, tail)
				header := theme.Symbol("┌─ ", "+- ") + label + " " + strings.Repeat(dash, w-5-ansi.StringWidth(label)) + theme.Symbol("┐", "+")
				cells[line-top][x] = components.Title(header)
			case box.bottom:
				cells[line-top][x] = components.Muted(theme.Symbol("└", "+") + strings.Repeat(dash, w-2) + theme.Symbol("┘", "+"))
			default:
				cells[line-top][x] = components.Muted(bar + blank[2:] + bar)
			}
		}
		if x == 0 || y < 0 {
			continue
		}
		edge := box.edge
		column, target := "?", "?"
		if !edge.Incomplete {
			if i == d.selected {
				column, target = edge.Columns[pair], edge.Targets[pair]
			} else {
				column, target = strings.Join(edge.Columns, ", "), strings.Join(edge.Targets, ", ")
			}
		}
		line := strings.Repeat(dash, gap-1)
		if i == d.selected {
			line = theme.Symbol("━━━", "===")
		}
		connector := line + relationshipArrow(edge)
		if edge.Reverse {
			connector = relationshipArrow(edge) + line
		}
		cells[y][x-2] = bar + field(column) + theme.Symbol("├", "+")
		cells[y][x-1] = connector
		cells[y][x] = theme.Symbol("┤", "+") + field(target) + bar
		if i == d.selected {
			for k := x - 2; k <= x; k++ {
				s := cells[y][k]
				cells[y][k] = components.Surface(ansi.StringWidth(s), 1, theme.Active.Selected, components.Title(s))
			}
		}
	}
	for y := range cells {
		lines[y+1] = strings.Join(cells[y], "")
	}
	return lines
}
