package cli

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/objectsearch"
)

func (p printer) search(ctx context.Context, pool db.Backend, args []string, limit int) error {
	var schema string
	if len(args) == 2 {
		schema = args[0]
	}
	result, err := objectsearch.Find(ctx, pool, schema, args[len(args)-1], limit)
	if err != nil {
		return err
	}
	p.audit.Result(len(result.Matches), result.Truncated)
	if p.machine {
		return json.NewEncoder(p.out).Encode(result)
	}
	r := &db.QueryResult{Columns: []string{"Kind", "Schema", "Table", "Name"}}
	for _, match := range result.Matches {
		r.Rows = append(r.Rows, []string{match.Kind, match.Schema, match.Table, match.Name})
	}
	if err := p.table(r); err != nil {
		return err
	}
	if result.Truncated {
		if _, err := fmt.Fprintln(p.out, "Results truncated by --limit"); err != nil {
			return err
		}
	}
	if result.Partial {
		_, err := fmt.Fprintln(p.out, "Results are partial · some column or index metadata was skipped")
		return err
	}
	return nil
}
