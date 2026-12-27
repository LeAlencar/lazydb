package catalog

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/lealencar/lazydb/internal/db"
)

// JoinNames parses two endpoints. A separate schema argument preserves literal dots in table names.
func JoinNames(schema string, args []string) (Name, Name, error) {
	parse := func(arg string) Name {
		if s, t, ok := strings.Cut(arg, "."); ok {
			return Name{s, t}
		}
		return Name{schema, arg}
	}
	var from, to Name
	switch len(args) {
	case 2:
		from, to = parse(args[0]), parse(args[1])
	case 3:
		from, to = Name{args[0], args[1]}, Name{args[0], args[2]}
	}
	if from.Schema == "" || from.Table == "" || to.Schema == "" || to.Table == "" {
		return from, to, errors.New("invalid JOIN endpoints")
	}
	return from, to, nil
}

// Columns and Targets always point in the requested traversal direction.
// Reverse means the constraint belongs to the table on the right.
type Step struct {
	From    Name     `json:"from"`
	To      Name     `json:"to"`
	Key     string   `json:"foreign_key"`
	Columns []string `json:"columns"`
	Targets []string `json:"target_columns"`
	Reverse bool     `json:"reverse"`
}

type Path struct {
	Steps []Step `json:"steps"`
	SQL   string `json:"sql"`
}

type JoinResult struct {
	Driver    string `json:"driver"`
	From      Name   `json:"from"`
	To        Name   `json:"to"`
	Paths     []Path `json:"paths"`
	Ambiguous bool   `json:"ambiguous"`
	Truncated bool   `json:"truncated"`
}

type joinGraph map[Name][]Step

// SQLite records the spelling used in REFERENCES. Its identifier comparison
// folds ASCII letters only, so Unicode case folding can pick the wrong table.
func sqliteName(name string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' {
			return r + 'a' - 'A'
		}
		return r
	}, name)
}

var ErrNoPath = errors.New("no foreign key path")

// FindJoins returns the shortest declared paths and quoted SQL templates.
// The generated SQL is never executed.
func FindJoins(ctx context.Context, pool db.Backend, from, to Name) (JoinResult, error) {
	result := JoinResult{Driver: pool.Driver(), From: from, To: to}
	schema := from.Schema
	if from.Schema != to.Schema {
		schema = "" // A cross-schema join may traverse an intermediate schema.
	}
	tables, err := pool.ListTables(ctx, schema)
	if err != nil {
		return result, err
	}
	graph := make(joinGraph, len(tables))
	sqliteNames := make(map[Name]Name)
	for _, t := range tables {
		n := Name{t.Schema, t.Name}
		graph[n] = nil
		if result.Driver == "sqlite" {
			sqliteNames[Name{t.Schema, sqliteName(t.Name)}] = n
		}
	}
	for _, end := range []Name{from, to} {
		if _, ok := graph[end]; !ok {
			return result, fmt.Errorf("table %s is missing or not visible", end)
		}
	}
	load := func(n Name) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		keys, err := pool.ListForeignKeys(ctx, n.Schema, n.Table)
		if err != nil {
			return err
		}
		for _, k := range keys {
			target := Name{k.Schema, k.Table}
			if result.Driver == "sqlite" {
				target = sqliteNames[Name{k.Schema, sqliteName(k.Table)}]
			}
			if _, ok := graph[target]; !ok {
				continue
			}
			if len(k.Columns) == 0 || len(k.Columns) != len(k.References) || slices.Contains(k.References, "") {
				return fmt.Errorf("incomplete foreign key %s on %s", k.Name, n)
			}
			graph[n] = append(graph[n], Step{n, target, k.Name, k.Columns, k.References, false})
			if n != target {
				graph[target] = append(graph[target], Step{target, n, k.Name, k.References, k.Columns, true})
			}
		}
		return nil
	}
	// Direct joins need only the two endpoint lookups, even in a large schema.
	if err := load(from); err != nil {
		return result, err
	}
	if from != to {
		if err := load(to); err != nil {
			return result, err
		}
		if !slices.ContainsFunc(graph[from], func(e Step) bool { return e.To == to }) {
			for _, t := range tables {
				n := Name{t.Schema, t.Name}
				if n != from && n != to {
					if err := load(n); err != nil {
						return result, err
					}
				}
			}
		}
	}
	paths, truncated := graph.shortest(ctx, from, to)
	if err := ctx.Err(); err != nil {
		return result, err
	}
	if len(paths) == 0 {
		return result, fmt.Errorf("%w from %s to %s", ErrNoPath, from, to)
	}
	result.Ambiguous, result.Truncated = len(paths) > 1, truncated
	for _, steps := range paths {
		result.Paths = append(result.Paths, Path{steps, joinSQL(pool.Driver(), steps)})
	}
	return result, nil
}

// For a dense graph, enumerating entire paths in the BFS queue can take
// exponential space. Compute the distance once, then follow decreasing edges.
func (g joinGraph) shortest(ctx context.Context, from, to Name) ([][]Step, bool) {
	const maxPaths = 8
	distance := map[Name]int{to: 0}
	queue := []Name{to}
	for len(queue) != 0 {
		if ctx.Err() != nil {
			return nil, false
		}
		head := queue[0]
		queue = queue[1:]
		if head == from {
			break
		}
		for _, step := range g[head] {
			if _, seen := distance[step.To]; !seen {
				distance[step.To] = distance[head] + 1
				queue = append(queue, step.To)
			}
		}
	}
	if _, ok := distance[from]; !ok {
		return nil, false
	}
	var paths [][]Step
	var visit func(Name, []Step)
	visit = func(n Name, steps []Step) {
		if n == to && len(steps) > 0 {
			paths = append(paths, slices.Clone(steps))
			return
		}
		for _, e := range g[n] {
			// A self join needs a declared self-reference, not a round trip.
			next, reachable := distance[e.To]
			if (from == to && e.To == to) || (reachable && next == distance[n]-1) {
				visit(e.To, append(steps, e))
				if len(paths) > maxPaths || ctx.Err() != nil {
					return
				}
			}
		}
	}
	visit(from, nil)
	return paths[:min(len(paths), maxPaths)], len(paths) > maxPaths
}

func joinSQL(driver string, steps []Step) string {
	quote := func(name string) string { return db.QuoteIdentifier(driver, name) }
	table := func(n Name) string { return quote(n.Schema) + "." + quote(n.Table) }
	var sql strings.Builder
	fmt.Fprintf(&sql, "SELECT t0.*\nFROM %s t0", table(steps[0].From))
	for i, s := range steps {
		fmt.Fprintf(&sql, "\nJOIN %s t%d", table(s.To), i+1)
		for j, col := range s.Columns {
			op := " ON"
			if j > 0 {
				op = "AND"
			}
			fmt.Fprintf(&sql, "\n  %s t%d.%s = t%d.%s", op, i, quote(col), i+1, quote(s.Targets[j]))
		}
	}
	return sql.String()
}
