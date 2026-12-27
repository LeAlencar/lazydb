package tui

import (
	"context"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/lealencar/lazydb/internal/catalog"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/tui/components/sidebar"
)

type mapPosition struct {
	// The diagram starts at anchor. The selected edge can belong to any
	// table in it. The local map uses center as both source and anchor.
	anchor    catalog.Name
	center    catalog.Name
	row, pair int
}

type relationshipMap struct {
	mapPosition
	graph   catalog.RelationshipGraph
	trail   []mapPosition
	diagram bool
}

func (m *Model) showRelationships(diagram bool) tea.Cmd {
	pool, schemas := m.pool, m.sidebar.Schemas()
	root := catalog.Name(m.currentTable())
	if pool == nil || root.Table == "" {
		return nil
	}
	owner, cancel := context.WithCancel(m.session)
	start := mapPosition{anchor: root, center: root}
	p := &switcher{title: "Relationship map", loading: true, cancel: cancel,
		relationships: &relationshipMap{mapPosition: start, diagram: diagram}}
	m.picker = p
	m.beginWork(searchWork)
	return request(owner, 15*time.Second, func(ctx context.Context) tea.Msg {
		tables := make(map[string][]db.TableInfo, len(schemas))
		for _, s := range schemas {
			tables[s.Name] = s.Tables
		}
		graph, err := catalog.Relationships(ctx, pool, root, tables)
		msg := pickerResult{target: p, relationships: &relationshipMap{mapPosition: start, graph: graph, diagram: diagram}}
		if err != nil {
			msg.failed = true
			msg.note = "Table unavailable"
			if ctx.Err() != nil {
				msg.note = "Metadata lookup timed out"
			}
		}
		return msg
	})
}

// Exploring the snapshot never changes the underlying panel, editor or table
// bookmark. Only Enter hands a raw, schema-qualified target to the browser.
func (m *Model) relationshipKey(key string) tea.Cmd {
	p := m.picker.relationships
	switch key {
	case "ctrl+c":
		return tea.Quit
	case "esc", "ctrl+k", "q":
		m.closePicker()
		return nil
	}
	links := p.graph.Links[p.center]
	if len(links) == 0 || m.picker.note != "" {
		return nil
	}
	edge := links[p.row]
	if p.diagram && p.moveDiagram(key, m.width, m.height) {
		return nil
	}
	switch key {
	case "d":
		p.diagram = !p.diagram
	case "i":
		m.dialog = relationshipInspector(edge)
	case "up", "k":
		p.anchor, p.row, p.pair = p.center, max(0, p.row-1), 0
	case "down", "j":
		p.anchor, p.row, p.pair = p.center, min(len(links)-1, p.row+1), 0
	case "home", "g":
		p.anchor, p.row, p.pair = p.center, 0, 0
	case "end", "G":
		p.anchor, p.row, p.pair = p.center, len(links)-1, 0
	case "tab", "shift+tab":
		if n := len(edge.Columns); !edge.Incomplete && n > 1 {
			delta := 1
			if key == "shift+tab" {
				delta = -1
			}
			p.pair = (p.pair + n + delta) % n
		}
	case "right", "l", "c":
		if p.diagram && edge.To == p.anchor || !p.diagram && edge.To == p.center {
			return nil
		}
		p.trail = append(p.trail, p.mapPosition)
		if len(p.trail) > 100 {
			p.trail = p.trail[1:]
		}
		p.mapPosition = mapPosition{anchor: edge.To, center: edge.To}
		// Prefer a new destination over immediately retracing this hop.
		for i, next := range p.graph.Links[p.center] {
			if next.To != edge.From && next.To != p.center {
				p.row = i
				break
			}
		}
	case "left", "h", "backspace":
		if i := len(p.trail) - 1; i >= 0 {
			p.mapPosition, p.trail = p.trail[i], p.trail[:i]
		}
	case "enter":
		m.closePicker()
		return m.openTable(sidebar.TableSelectedMsg(edge.To))
	}
	return nil
}
