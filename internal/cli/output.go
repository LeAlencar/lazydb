package cli

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/lealencar/lazydb/internal/audit"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/errcode"
	"github.com/lealencar/lazydb/internal/export"
	"github.com/lealencar/lazydb/internal/render"
)

type printer struct {
	audit                *audit.Operation
	out, err             io.Writer
	width                int
	colors, machine, csv bool
}

func (p printer) table(data *db.QueryResult) error {
	_, err := fmt.Fprintln(p.out, render.NewGrid(data).Table(p.width, p.colors))
	return err
}

func (p printer) names(key string, names []string) error {
	p.audit.Result(len(names), false)
	if p.machine {
		return json.NewEncoder(p.out).Encode(map[string][]string{key: names})
	}
	r := &db.QueryResult{Columns: []string{strings.TrimSuffix(key, "s")}}
	for _, name := range names {
		r.Rows = append(r.Rows, []string{name})
	}
	return p.table(r)
}

func (p printer) database(ctx context.Context, pool db.Backend, cmd string, args []string, sql string, opts options) error {
	switch cmd {
	case "context", "join":
		if opts.budget > 0 {
			return p.focus(ctx, pool, args, opts)
		}
		return p.catalog(ctx, pool, cmd, args, opts.limit, opts.table, opts.depth)
	case "search":
		return p.search(ctx, pool, args, opts.limit)
	case "ping":
		if p.machine {
			return json.NewEncoder(p.out).Encode(map[string]any{"ok": true, "driver": pool.Driver(), "database": pool.Database(), "schema": pool.DefaultSchema()})
		}
		return p.table(&db.QueryResult{Columns: []string{"Status", "Driver", "Database", "Schema"}, Rows: [][]string{{"Connected", pool.Driver(), pool.Database(), pool.DefaultSchema()}}})
	case "databases", "schemas":
		list := pool.ListSchemas
		if cmd == "databases" {
			list = pool.ListDatabases
		}
		names, err := list(ctx)
		if err != nil {
			return err
		}
		return p.names(cmd, names)
	case "tables":
		var schema string
		if len(args) > 0 {
			schema = args[0]
		}
		tables, err := pool.ListTables(ctx, schema)
		if err != nil {
			return err
		}
		p.audit.Result(len(tables), false)
		if p.machine {
			return json.NewEncoder(p.out).Encode(map[string]any{"tables": tables})
		}
		r := &db.QueryResult{Columns: []string{"Schema", "Name", "Kind"}}
		for _, t := range tables {
			kind := "table"
			if t.IsView {
				kind = "view"
			}
			r.Rows = append(r.Rows, []string{t.Schema, t.Name, kind})
		}
		return p.table(r)
	case "describe":
		schema, table := pool.DefaultSchema(), args[0]
		if len(args) == 2 {
			schema, table = args[0], args[1]
		} else if s, t, ok := strings.Cut(table, "."); ok {
			schema, table = s, t
		}
		cols, err := pool.DescribeTable(ctx, schema, table)
		if err != nil {
			return err
		}
		if len(cols) == 0 {
			return fmt.Errorf("no visible columns for %s.%s", schema, table)
		}
		indexes, err := pool.ListIndexes(ctx, schema, table)
		if err != nil {
			return err
		}
		keys, err := pool.ListForeignKeys(ctx, schema, table)
		if err != nil {
			return err
		}
		p.audit.Result(len(cols), false)
		if p.machine {
			return json.NewEncoder(p.out).Encode(map[string]any{"schema": schema, "table": table, "columns": cols, "indexes": indexes, "foreign_keys": keys})
		}
		fmt.Fprintln(p.out, render.Cell(schema+"."+table))
		for _, section := range []*db.QueryResult{render.Columns(cols), render.Indexes(indexes), render.ForeignKeys(keys)} {
			if len(section.Rows) > 0 {
				fmt.Fprintln(p.out)
				if err := p.table(section); err != nil {
					return err
				}
			}
		}
		return nil
	case "explain":
		return p.explain(ctx, pool, sql)
	case "query":
		start := time.Now()
		result, err := pool.ReadQuery(ctx, sql, opts.limit)
		if err != nil {
			return errcode.Diagnose(err, sql)
		}
		if opts.budget > 0 {
			fit, err := (export.QueryBudget{Tokens: opts.budget, Newline: true}).Fit(ctx, result)
			if err == export.ErrQueryBudget {
				return errcode.InvalidInput.Wrap(err)
			}
			if err != nil {
				return err
			}
			p.audit.Result(fit.RowCount, fit.Truncated)
			return json.NewEncoder(p.out).Encode(fit)
		}
		return p.query(sql, result, time.Since(start))
	}
	return fmt.Errorf("unknown command %q", cmd)
}

func (p printer) query(sql string, r *db.QueryResult, elapsed time.Duration) error {
	p.audit.Result(len(r.Rows), r.Truncated)
	if p.csv {
		w := csv.NewWriter(p.out)
		if err := w.Write(r.Columns); err != nil {
			return err
		}
		if err := w.WriteAll(r.Rows); err != nil {
			return err
		}
		if r.Truncated {
			fmt.Fprintln(p.err, r.Summary())
		}
		return nil
	}
	if p.machine {
		return export.WriteJSON(p.out, r)
	}
	lines, _ := render.SQL(sql, p.width, p.colors, -1, 0)
	fmt.Fprintln(p.out, strings.Join(lines, "\n"))
	fmt.Fprintln(p.out)
	if err := p.table(r); err != nil {
		return err
	}
	_, err := fmt.Fprintf(p.out, "\n%s · %s\n", r.Summary(), elapsed.Round(time.Microsecond))
	return err
}
