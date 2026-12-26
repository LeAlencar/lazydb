package cli

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/render"
)

// The explicit schema form keeps table names containing dots intact.
func joinNames(schema string, args []string) (catalogName, catalogName, error) {
	parse := func(arg string) catalogName {
		if s, t, ok := strings.Cut(arg, "."); ok {
			return catalogName{s, t}
		}
		return catalogName{schema, arg}
	}
	var from, to catalogName
	switch len(args) {
	case 2:
		from, to = parse(args[0]), parse(args[1])
	case 3:
		from, to = catalogName{args[0], args[1]}, catalogName{args[0], args[2]}
	}
	if from.Schema == "" || from.Table == "" || to.Schema == "" || to.Table == "" {
		return from, to, errors.New("usage: lazydb join [schema] from_table to_table")
	}
	return from, to, nil
}

// Columns and TargetColumns always point in the requested traversal direction.
// Reverse means the constraint belongs to the table on the right.
type joinStep struct {
	From    catalogName `json:"from"`
	To      catalogName `json:"to"`
	Key     string      `json:"foreign_key"`
	Columns []string    `json:"columns"`
	Targets []string    `json:"target_columns"`
	Reverse bool        `json:"reverse"`
}

type joinPath struct {
	Steps []joinStep `json:"steps"`
	SQL   string     `json:"sql"`
}

type joinResult struct {
	Driver    string      `json:"driver"`
	From      catalogName `json:"from"`
	To        catalogName `json:"to"`
	Paths     []joinPath  `json:"paths"`
	Ambiguous bool        `json:"ambiguous"`
	Truncated bool        `json:"truncated"`
}

type joinGraph map[catalogName][]joinStep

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

func discoverJoins(ctx context.Context, pool db.Backend, from, to catalogName) (joinResult, error) {
	result := joinResult{Driver: pool.Driver(), From: from, To: to}
	schema := from.Schema
	if from.Schema != to.Schema {
		schema = "" // A cross-schema join may traverse an intermediate schema.
	}
	tables, err := pool.ListTables(ctx, schema)
	if err != nil {
		return result, err
	}
	graph := make(joinGraph, len(tables))
	sqliteNames := make(map[catalogName]catalogName)
	for _, t := range tables {
		n := catalogName{t.Schema, t.Name}
		graph[n] = nil
		if result.Driver == "sqlite" {
			sqliteNames[catalogName{t.Schema, sqliteName(t.Name)}] = n
		}
	}
	for _, end := range []catalogName{from, to} {
		if _, ok := graph[end]; !ok {
			return result, fmt.Errorf("table %s is missing or not visible", end)
		}
	}
	load := func(n catalogName) error {
		keys, err := pool.ListForeignKeys(ctx, n.Schema, n.Table)
		if err != nil {
			return err
		}
		for _, k := range keys {
			target := catalogName{k.Schema, k.Table}
			if result.Driver == "sqlite" {
				target = sqliteNames[catalogName{k.Schema, sqliteName(k.Table)}]
			}
			if _, ok := graph[target]; !ok {
				continue
			}
			if len(k.Columns) == 0 || len(k.Columns) != len(k.References) || slices.Contains(k.References, "") {
				return fmt.Errorf("incomplete foreign key %s on %s", k.Name, n)
			}
			graph[n] = append(graph[n], joinStep{n, target, k.Name, k.Columns, k.References, false})
			if n != target {
				graph[target] = append(graph[target], joinStep{target, n, k.Name, k.References, k.Columns, true})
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
		if !slices.ContainsFunc(graph[from], func(e joinStep) bool { return e.To == to }) {
			for _, t := range tables {
				n := catalogName{t.Schema, t.Name}
				if n != from && n != to {
					if err := load(n); err != nil {
						return result, err
					}
				}
			}
		}
	}
	paths, truncated := graph.shortest(from, to)
	if len(paths) == 0 {
		return result, fmt.Errorf("no foreign key path from %s to %s", from, to)
	}
	result.Ambiguous, result.Truncated = len(paths) > 1, truncated
	for _, steps := range paths {
		result.Paths = append(result.Paths, joinPath{steps, joinSQL(pool.Driver(), steps)})
	}
	return result, nil
}

// For a dense graph, enumerating entire paths in the BFS queue can take
// exponential space. Compute the distance once, then follow decreasing edges.
func (g joinGraph) shortest(from, to catalogName) ([][]joinStep, bool) {
	const maxPaths = 8
	distance := map[catalogName]int{to: 0}
	queue := []catalogName{to}
	for len(queue) != 0 {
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
	var paths [][]joinStep
	var visit func(catalogName, []joinStep)
	visit = func(n catalogName, steps []joinStep) {
		if n == to && len(steps) > 0 {
			paths = append(paths, slices.Clone(steps))
			return
		}
		for _, e := range g[n] {
			// A self join needs a declared self-reference, not a round trip.
			next, reachable := distance[e.To]
			if (from == to && e.To == to) || (reachable && next == distance[n]-1) {
				visit(e.To, append(steps, e))
				if len(paths) > maxPaths {
					return
				}
			}
		}
	}
	visit(from, nil)
	return paths[:min(len(paths), maxPaths)], len(paths) > maxPaths
}

func joinSQL(driver string, steps []joinStep) string {
	quote := func(name string) string { return db.QuoteIdentifier(driver, name) }
	table := func(n catalogName) string { return quote(n.Schema) + "." + quote(n.Table) }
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

func (p printer) joinExamples(result joinResult) error {
	var out strings.Builder
	for i, path := range result.Paths {
		if result.Ambiguous {
			if i != 0 {
				out.WriteByte('\n')
			}
			fmt.Fprintf(&out, "Shortest path %d\n", i+1)
		}
		lines, _ := render.SQL(path.SQL, p.width, p.colors, -1, 0)
		out.WriteString(strings.Join(lines, "\n"))
		out.WriteByte('\n')
	}
	if result.Truncated {
		out.WriteString("Additional shortest paths omitted\n")
	}
	_, err := fmt.Fprint(p.out, out.String())
	return err
}
