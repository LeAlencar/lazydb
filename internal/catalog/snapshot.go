// Package catalog discovers schema metadata and declared foreign key paths
// for the CLI and MCP tools without reading application rows.
package catalog

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/lealencar/lazydb/internal/db"
)

const MaxDepth = 3

type Name struct {
	Schema string `json:"schema" toml:"schema"`
	Table  string `json:"table" toml:"table"`
}

func (n Name) String() string { return n.Schema + "." + n.Table }

// Omit default expressions, which can be large and can contain application data.
type Column struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Nullable bool   `json:"nullable"`
	Primary  bool   `json:"primary_key,omitempty"`
}

type Table struct {
	Name
	View    bool            `json:"is_view,omitempty"`
	Columns []Column        `json:"columns"`
	Keys    []db.ForeignKey `json:"foreign_keys"`
}

type Snapshot struct {
	Driver    string  `json:"driver"`
	Schema    string  `json:"schema"`
	Tables    []Table `json:"tables"`
	Total     int     `json:"total_tables"`
	Truncated bool    `json:"truncated"`
	Scope     *Scope  `json:"scope,omitempty"`
	Partial   bool    `json:"partial,omitempty"`
}

type Scope struct {
	Table string `json:"table"`
	Depth int    `json:"depth"`
}

// Inspect lists tables in catalog order, or in breadth-first order around
// table. Only returned tables incur detailed metadata lookups.
func Inspect(ctx context.Context, pool db.Backend, schema, table string, depth, limit int) (Snapshot, error) {
	return inspect(ctx, pool, schema, table, depth, limit, false)
}

func inspect(ctx context.Context, pool db.Backend, schema, table string, depth, limit int, ranked bool) (Snapshot, error) {
	if limit < 1 || limit > 10000 || depth < 0 || depth > MaxDepth {
		return Snapshot{}, errors.New("invalid catalog limit or relationship depth")
	}
	if schema == "" {
		schema = pool.DefaultSchema()
	}
	tables, err := pool.ListTables(ctx, schema)
	if err != nil {
		return Snapshot{}, err
	}
	s := Snapshot{
		Driver: pool.Driver(), Schema: schema,
		Tables: make([]Table, 0, min(len(tables), limit)),
	}
	if table != "" {
		s.Scope = &Scope{table, depth}
		if err := s.neighborhood(ctx, pool, tables, limit, ranked); err != nil {
			return Snapshot{}, err
		}
	} else {
		if ranked {
			// Incremental context needs a stable prefix even at the table cap.
			tables = slices.Clone(tables)
			slices.SortFunc(tables, func(a, b db.TableInfo) int {
				return cmp.Compare(a.Name, b.Name)
			})
		}
		s.Total = len(tables)
		for _, t := range tables[:min(limit, len(tables))] {
			if err := s.describe(ctx, pool, t); err != nil {
				return Snapshot{}, err
			}
		}
	}
	s.Truncated = s.Total > len(s.Tables)
	if err := ctx.Err(); err != nil {
		return Snapshot{}, err
	}
	return s, nil
}

func (s *Snapshot) describe(ctx context.Context, pool db.Backend, t db.TableInfo) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	cols, err := pool.DescribeTable(ctx, t.Schema, t.Name)
	if err != nil {
		return err
	}
	keys, err := pool.ListForeignKeys(ctx, t.Schema, t.Name)
	if err != nil {
		return err
	}
	entry := Table{
		Name: Name{t.Schema, t.Name}, View: t.IsView,
		Columns: make([]Column, len(cols)), Keys: keys,
	}
	for i, c := range cols {
		entry.Columns[i] = Column{c.Name, c.DataType, c.IsNullable, c.IsPrimary}
	}
	s.Tables = append(s.Tables, entry)
	return nil
}

func (s *Snapshot) neighborhood(ctx context.Context, pool db.Backend, tables []db.TableInfo, limit int, ranked bool) error {
	// Accept only the exact root spelling. SQLite may report a different
	// spelling for a REFERENCES target, so resolve those against visible names.
	key := func(schema, table string) Name {
		if s.Driver == "sqlite" {
			table = sqliteName(table)
		}
		return Name{schema, table}
	}
	visible := make(map[Name]db.TableInfo, len(tables))
	for _, t := range tables {
		visible[key(t.Schema, t.Name)] = t
	}
	start := key(s.Schema, s.Scope.Table)
	root, ok := visible[start]
	if !ok || root.Name != s.Scope.Table {
		return fmt.Errorf("table %s.%s is missing or not visible", s.Schema, s.Scope.Table)
	}
	type visit struct {
		table db.TableInfo
		depth int
	}
	queue := []visit{{root, 0}}
	seen := map[Name]bool{start: true}
	for i := 0; i < len(queue); i++ {
		cur := queue[i]
		if i == limit {
			// Found more tables than the budget. If any would need to
			// expand, total_tables is a lower bound on the neighborhood.
			s.Partial = s.Partial || cur.depth < s.Scope.Depth
			break
		}
		if err := s.describe(ctx, pool, cur.table); err != nil {
			return err
		}
		if cur.depth == s.Scope.Depth {
			continue
		}
		incoming, err := db.Incoming(ctx, pool, cur.table.Schema, cur.table.Name)
		if err != nil {
			return err
		}
		first := len(queue)
		for _, links := range [][]db.ForeignKey{s.Tables[i].Keys, incoming} {
			for _, fk := range links {
				n := key(fk.Schema, fk.Table)
				if seen[n] {
					continue
				}
				t, ok := visible[n]
				if !ok {
					s.Partial = true
					continue
				}
				seen[n] = true
				queue = append(queue, visit{t, cur.depth + 1})
			}
		}
		if ranked {
			// Break ties after visibility checks and before applying the
			// table cap. Preserve driver order for unbudgeted snapshots.
			slices.SortFunc(queue[first:], func(a, b visit) int {
				return cmp.Compare(a.table.Name, b.table.Name)
			})
		}
	}
	s.Total = len(queue)
	return nil
}
