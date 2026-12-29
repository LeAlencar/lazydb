package tui

import (
	"context"
	"slices"
	"strings"

	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/plan"
)

type planViewer struct {
	nodes               []plan.Operator
	postgres, truncated bool
	folded              []bool
	visible             []int
	cursor              int // index in visible
	detail              bool
	offset              int // wrapped line in the focused operator
}

func inspectPlan(ctx context.Context, pool db.Backend, sql string) (*planViewer, error) {
	estimate, err := plan.InspectJSON(ctx, pool, sql)
	if err != nil {
		return nil, err
	}
	nodes, err := estimate.Operators(ctx)
	if err != nil {
		return nil, err
	}
	p := &planViewer{
		nodes: nodes, postgres: estimate.Driver == "postgres", truncated: estimate.Truncated,
		folded: make([]bool, len(nodes)), visible: make([]int, 0, len(nodes)),
	}
	p.rebuild(0)
	return p, nil
}

func (p *planViewer) rebuild(selected int) {
	p.visible = p.visible[:0]
	for i := 0; i < len(p.nodes); {
		if i == selected {
			p.cursor = len(p.visible)
		}
		p.visible = append(p.visible, i)
		if p.folded[i] {
			i = p.nodes[i].End
		} else {
			i++
		}
	}
}

// Only the leading SQLite operation is a cue. A table or index name can
// itself contain SCAN or SEARCH, and the rest of the detail varies by version.
func sqliteAccess(detail string) string {
	op, _, _ := strings.Cut(detail, " ")
	switch op {
	case "SCAN", "SEARCH":
		return op
	}
	return ""
}

// Include hidden matches and open only the path to the new selection.
func (p *planViewer) jump(delta int) {
	start, count := p.visible[p.cursor], len(p.nodes)
	for i := (start + delta + count) % count; i != start; i = (i + delta + count) % count {
		node := p.nodes[i]
		if node.HighCost || node.HighRows || !p.postgres && sqliteAccess(node.Name) != "" {
			for parent := node.Parent; parent >= 0; parent = p.nodes[parent].Parent {
				p.folded[parent] = false
			}
			p.rebuild(i)
			return
		}
	}
}

func planMove(key string, cursor, page, last int) int {
	cursor = min(cursor, last)
	switch key {
	case "up", "k":
		cursor--
	case "down", "j":
		cursor++
	case "pgup":
		cursor -= page
	case "pgdown":
		cursor += page
	case "home", "g":
		cursor = 0
	case "end", "G":
		cursor = last
	}
	return max(0, min(cursor, last))
}

func (m *Model) planKey(key string) {
	p := m.dialog.plan
	if key == "q" || key == "esc" && !p.detail {
		m.dialog = nil
		return
	}
	layout := m.planLayout()
	if p.detail {
		switch key {
		case "esc", "enter", "backspace", "tab":
			p.detail, p.offset = false, 0
		default:
			last := max(0, len(p.details(layout.width))-layout.rows)
			p.offset = planMove(key, p.offset, layout.rows, last)
		}
		return
	}
	i := p.visible[p.cursor]
	branch := p.nodes[i].End > i+1
	switch key {
	case "enter", "tab":
		p.detail = true
	case "left", "h":
		if branch && !p.folded[i] {
			p.folded[i] = true
			p.rebuild(i)
		} else if parent := p.nodes[i].Parent; parent >= 0 {
			p.cursor, _ = slices.BinarySearch(p.visible, parent)
		}
	case "right", "l":
		if p.folded[i] {
			p.folded[i] = false
			p.rebuild(i)
		} else if branch {
			p.cursor++
		}
	case "space":
		if branch {
			p.folded[i] = !p.folded[i]
			p.rebuild(i)
		}
	case "n":
		p.jump(1)
	case "N":
		p.jump(-1)
	default:
		p.cursor = planMove(key, p.cursor, layout.rows, len(p.visible)-1)
	}
}
