package catalog

import (
	"context"
	"errors"
	"slices"

	"github.com/lealencar/lazydb/internal/db"
)

const (
	RelationshipDepth = 2
	maxMapTables      = 24
	maxMapKeys        = 64
)

// A Relationship is one constraint viewed from either endpoint. Step keeps
// columns in traversal order, including when the arrow points back at From.
type Relationship struct {
	Step
	Cycle, Incomplete bool
}

type RelationshipGraph struct {
	Links              map[Name][]Relationship
	Partial, Truncated bool
}

// Relationships uses the Explorer's existing table list as its visibility
// boundary. It never lists the catalog again or fetches columns or records.
func Relationships(ctx context.Context, pool db.Backend, root Name, tables map[string][]db.TableInfo) (RelationshipGraph, error) {
	if err := ctx.Err(); err != nil {
		return RelationshipGraph{}, err
	}
	g := RelationshipGraph{Links: make(map[Name][]Relationship)}
	sqlite := pool.Driver() == "sqlite"
	resolve := func(n Name) (Name, bool) {
		if _, known := g.Links[n]; known {
			return n, true
		}
		// SQLite can preserve a different spelling in REFERENCES.
		want := n.Table
		if sqlite {
			want = sqliteName(want)
		}
		for _, t := range tables[n.Schema] {
			if t.Name == n.Table || sqlite && sqliteName(t.Name) == want {
				return Name{n.Schema, t.Name}, true
			}
		}
		return Name{}, false
	}
	if name, ok := resolve(root); !ok || name != root {
		return RelationshipGraph{}, errors.New("table missing from Explorer")
	}

	g.Links[root] = nil
	defer g.markCycles()
	type constraint struct {
		child Name
		key   string
	}
	seen := make(map[constraint]bool)
	queue := []Name{root}
	depth := map[Name]int{root: 0}
	// Breadth first, so every in-scope table is known before visiting the
	// perimeter. There, read outgoing keys only to close cycles and self-links.
	for i := 0; i < len(queue); i++ {
		from := queue[i]
		for _, reverse := range []bool{false, true} {
			if reverse && depth[from] == RelationshipDepth {
				continue
			}
			if err := ctx.Err(); err != nil {
				return g, err
			}
			var keys []db.ForeignKey
			var err error
			if reverse {
				keys, err = db.Incoming(ctx, pool, from.Schema, from.Table)
			} else {
				keys, err = pool.ListForeignKeys(ctx, from.Schema, from.Table)
			}
			if err != nil {
				g.Partial = true
				continue
			}
			if len(keys) > maxMapKeys {
				keys = keys[:maxMapKeys]
				g.Truncated = true
			}
			for _, k := range keys {
				if err := ctx.Err(); err != nil {
					return g, err
				}
				to, ok := resolve(Name{k.Schema, k.Table})
				if !ok {
					g.Partial = true
					continue
				}
				id := constraint{from, k.Name}
				if reverse {
					id.child = to
				}
				if seen[id] {
					continue
				}
				if len(seen) == maxMapKeys {
					g.Truncated = true
					return g, nil
				}
				if _, known := depth[to]; !known {
					if depth[from] == RelationshipDepth {
						continue
					}
					if len(queue) == maxMapTables {
						g.Truncated = true
						continue
					}
					depth[to] = depth[from] + 1
					queue = append(queue, to)
				}
				seen[id] = true
				g.link(Step{from, to, k.Name, k.Columns, k.References, reverse})
			}
		}
	}
	return g, ctx.Err()
}

func (g *RelationshipGraph) link(step Step) {
	incomplete := len(step.Columns) == 0 || len(step.Columns) != len(step.Targets) ||
		slices.Contains(step.Columns, "") || slices.Contains(step.Targets, "")
	g.Partial = g.Partial || incomplete
	g.Links[step.From] = append(g.Links[step.From], Relationship{Step: step, Incomplete: incomplete})
	if step.From != step.To {
		back := Step{step.To, step.From, step.Key, step.Targets, step.Columns, !step.Reverse}
		g.Links[step.To] = append(g.Links[step.To], Relationship{Step: back, Incomplete: incomplete})
	}
}

// Only directed return paths form cycles. In particular, two different
// references to one parent do not form a cycle just because we can walk back.
func (g RelationshipGraph) markCycles() {
	paths := make(map[Name]map[Name]bool)
	for from := range g.Links {
		reachable := make(map[Name]bool)
		paths[from] = reachable
		var visit func(Name)
		visit = func(n Name) {
			if reachable[n] {
				return
			}
			reachable[n] = true
			for _, edge := range g.Links[n] {
				if !edge.Reverse {
					visit(edge.To)
				}
			}
		}
		visit(from)
	}
	for from, links := range g.Links {
		for i, edge := range links {
			links[i].Cycle = edge.To != from && paths[from][edge.To] && paths[edge.To][from]
		}
	}
}
