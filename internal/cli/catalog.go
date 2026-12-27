package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/lealencar/lazydb/internal/catalog"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/errcode"
)

func (p printer) catalog(ctx context.Context, pool db.Backend, cmd string, args []string, limit int, table string, depth int) error {
	if cmd == "join" {
		from, to, err := catalog.JoinNames(pool.DefaultSchema(), args)
		if err != nil {
			return errcode.InvalidInput.New("usage: lazydb join [schema] from_table to_table")
		}
		result, err := catalog.FindJoins(ctx, pool, from, to)
		if err != nil {
			return err
		}
		p.audit.Result(len(result.Paths), result.Truncated)
		if p.machine {
			return json.NewEncoder(p.out).Encode(result)
		}
		return p.joinExamples(result)
	}
	var schema string
	if len(args) > 0 {
		schema = args[0]
	}
	snapshot, err := catalog.Inspect(ctx, pool, schema, table, depth, limit)
	if err != nil {
		return err
	}
	p.audit.Result(len(snapshot.Tables), snapshot.Truncated)
	if p.machine {
		return json.NewEncoder(p.out).Encode(snapshot)
	}
	return p.contextTable(snapshot)
}

func (p printer) contextTable(snapshot catalog.Snapshot) error {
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
	if snapshot.Partial && snapshot.Truncated {
		_, err := fmt.Fprintf(p.out, "Partial neighborhood · Showing %d of at least %d tables and views · truncated\n", len(snapshot.Tables), snapshot.Total)
		return err
	}
	if snapshot.Partial {
		_, err := fmt.Fprintln(p.out, "Partial neighborhood · Some relationships point outside the visible schema")
		return err
	}
	if snapshot.Truncated {
		_, err := fmt.Fprintf(p.out, "Showing %d of %d tables and views · truncated\n", len(snapshot.Tables), snapshot.Total)
		return err
	}
	return nil
}
