package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/lealencar/lazydb/internal/db"
)

type catalogName struct {
	Schema string `json:"schema"`
	Table  string `json:"table"`
}

func (n catalogName) String() string { return n.Schema + "." + n.Table }

// Omit default expressions, which can be large and can contain application data.
type catalogColumn struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Nullable bool   `json:"nullable"`
	Primary  bool   `json:"primary_key,omitempty"`
}

type catalogTable struct {
	catalogName
	View    bool            `json:"is_view,omitempty"`
	Columns []catalogColumn `json:"columns"`
	Keys    []db.ForeignKey `json:"foreign_keys"`
}

type catalogSnapshot struct {
	Driver    string         `json:"driver"`
	Schema    string         `json:"schema"`
	Tables    []catalogTable `json:"tables"`
	Total     int            `json:"total_tables"`
	Truncated bool           `json:"truncated"`
}

func (p printer) catalog(ctx context.Context, pool db.Backend, cmd string, args []string, limit int) error {
	if cmd == "join" {
		from, to, err := joinNames(pool.DefaultSchema(), args)
		if err != nil {
			return err
		}
		result, err := discoverJoins(ctx, pool, from, to)
		if err != nil {
			return err
		}
		if p.machine {
			return json.NewEncoder(p.out).Encode(result)
		}
		return p.joinExamples(result)
	}
	schema := pool.DefaultSchema()
	if len(args) > 0 {
		schema = args[0]
	}
	tables, err := pool.ListTables(ctx, schema)
	if err != nil {
		return err
	}
	n := min(len(tables), limit)
	snapshot := catalogSnapshot{
		Driver: pool.Driver(), Schema: schema, Tables: make([]catalogTable, 0, n),
		Total: len(tables), Truncated: n < len(tables),
	}
	for _, table := range tables[:n] {
		cols, err := pool.DescribeTable(ctx, table.Schema, table.Name)
		if err != nil {
			return err
		}
		keys, err := pool.ListForeignKeys(ctx, table.Schema, table.Name)
		if err != nil {
			return err
		}
		t := catalogTable{
			catalogName: catalogName{table.Schema, table.Name}, View: table.IsView,
			Columns: make([]catalogColumn, len(cols)), Keys: keys,
		}
		for i, c := range cols {
			t.Columns[i] = catalogColumn{c.Name, c.DataType, c.IsNullable, c.IsPrimary}
		}
		snapshot.Tables = append(snapshot.Tables, t)
	}
	if p.machine {
		return json.NewEncoder(p.out).Encode(snapshot)
	}
	return p.contextTable(snapshot)
}

func (p printer) contextTable(snapshot catalogSnapshot) error {
	r := &db.QueryResult{Columns: []string{"Table", "Columns", "Foreign keys"}}
	for _, t := range snapshot.Tables {
		name := t.String()
		if t.View {
			name += " (view)"
		}
		var cols, links []string
		for _, c := range t.Columns {
			info := c.Name
			if c.Type != "" {
				info += " " + c.Type
			}
			if c.Nullable {
				info += "?"
			}
			if c.Primary {
				info += " PK"
			}
			cols = append(cols, info)
		}
		for _, fk := range t.Keys {
			links = append(links, fmt.Sprintf("(%s) → %s.%s (%s)", strings.Join(fk.Columns, ", "), fk.Schema, fk.Table, strings.Join(fk.References, ", ")))
		}
		if len(links) == 0 {
			links = []string{"—"}
		}
		r.Rows = append(r.Rows, []string{name, strings.Join(cols, ", "), strings.Join(links, " · ")})
	}
	if err := p.table(r); err != nil {
		return err
	}
	if snapshot.Truncated {
		_, err := fmt.Fprintf(p.out, "Showing %d of %d tables and views · truncated\n", len(snapshot.Tables), snapshot.Total)
		return err
	}
	return nil
}
