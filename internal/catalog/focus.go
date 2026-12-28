package catalog

import (
	"cmp"
	"context"
	"errors"
	"slices"

	"github.com/lealencar/lazydb/internal/db"
)

var ErrBudget = errors.New("context budget too small for the focus table and its primary key, increase the budget")

// Focused is the budgeted wire format. All endpoints share one schema.
// An absent nullable, pk or view flag means false.
type Focused struct {
	Driver              string       `json:"driver"`
	Schema              string       `json:"schema"`
	Scope               Scope        `json:"scope"`
	Tables              []FocusTable `json:"tables"`
	Keys                []FocusKey   `json:"foreign_keys"`
	Glossary            []Annotation `json:"glossary,omitempty"`
	Total               int          `json:"total_tables"`
	Truncated           bool         `json:"truncated"`
	Partial             bool         `json:"partial"`
	OmittedColumns      int          `json:"omitted_columns"`
	OmittedKeys         int          `json:"omitted_foreign_keys"`
	OmittedDescriptions int          `json:"omitted_descriptions"`
	OmittedGlossary     int          `json:"omitted_glossary_entries,omitempty"`
	Budget              int          `json:"budget"`
	Estimated           int          `json:"estimated_tokens"`
}

type FocusTable struct {
	Table       string        `json:"table"`
	View        bool          `json:"view,omitempty"`
	Columns     []FocusColumn `json:"columns"`
	Sensitivity string        `json:"sensitivity,omitempty"`
	Description string        `json:"description,omitempty"`
}

type FocusColumn struct {
	Name        string `json:"name"`
	Type        string `json:"type,omitempty"`
	Nullable    bool   `json:"nullable,omitempty"`
	Primary     bool   `json:"pk,omitempty"`
	Sensitivity string `json:"sensitivity,omitempty"`
	Description string `json:"description,omitempty"`
}

type FocusKey struct {
	Name    string   `json:"name"`
	From    string   `json:"from"`
	Columns []string `json:"columns"`
	To      string   `json:"to"`
	Targets []string `json:"target_columns"`
}

// Focus uses the same bounded, visibility-scoped traversal as Inspect.
// No annotation can add a candidate or change traversal order.
func Focus(ctx context.Context, pool db.Backend, schema, table string, depth, limit int, opts FocusOptions) (Focused, error) {
	if table == "" || opts.Budget < 1 {
		return Focused{}, errors.New("context requires an exact table and a positive budget")
	}
	s, err := inspect(ctx, pool, schema, table, depth, limit, true)
	if err != nil {
		return Focused{}, err
	}
	return fit(ctx, s, opts)
}

type FocusOptions struct {
	Budget      int
	Annotations Annotations
	Markdown    bool
}

// A complete constraint and any newly needed table, primary key and
// endpoint columns are admitted together. Use table indexes in BFS order.
type edge struct {
	from, to int
	key      FocusKey
}

type columnRef struct {
	table int
	name  string
}

// Index only the described portion of the visible neighborhood. In
// particular, a REFERENCES clause alone cannot establish visibility.
func focusEdges(ctx context.Context, s *Snapshot) ([]edge, error) {
	canonical := func(name string) string {
		if s.Driver == "sqlite" {
			return sqliteName(name)
		}
		return name
	}
	tables := make(map[string]int, len(s.Tables))
	columns := make(map[columnRef]string)
	for i, t := range s.Tables {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		tables[canonical(t.Table)] = i
		for _, c := range t.Columns {
			columns[columnRef{i, canonical(c.Name)}] = c.Name
		}
	}
	resolve := func(table int, names []string) []string {
		result := make([]string, len(names))
		for i, name := range names {
			result[i] = columns[columnRef{table, canonical(name)}]
			if result[i] == "" {
				return nil
			}
		}
		return result
	}
	var edges []edge
	for i, t := range s.Tables {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		for _, k := range t.Keys {
			j, ok := tables[canonical(k.Table)]
			if !ok || k.Schema != s.Schema {
				continue
			}
			src, dst := resolve(i, k.Columns), resolve(j, k.References)
			if len(src) == 0 || len(src) != len(dst) {
				s.Partial = true
				continue
			}
			edges = append(edges, edge{i, j, FocusKey{k.Name, t.Table, src, s.Tables[j].Table, dst}})
		}
	}
	slices.SortFunc(edges, func(a, b edge) int {
		return cmp.Or(cmp.Compare(max(a.from, a.to), max(b.from, b.to)),
			cmp.Compare(min(a.from, a.to), min(b.from, b.to)), cmp.Compare(a.from, b.from),
			cmp.Compare(a.key.Name, b.key.Name), slices.Compare(a.key.Columns, b.key.Columns), slices.Compare(a.key.Targets, b.key.Targets))
	})
	return edges, ctx.Err()
}
