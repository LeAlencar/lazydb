package mcpserver

import (
	"context"
	"errors"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/lealencar/lazydb/internal/catalog"
)

type contextArgs struct {
	Snapshot bool   `json:"snapshot,omitempty" jsonschema:"Save a new snapshot, replacing the previous handle. Session-only unless the operator enables persistence. Check partial and truncated. Excludes budget."`
	Since    string `json:"since,omitempty" jsonschema:"Return only changes from this snapshot_id on the same connection with identical schema, table, depth and limit. Excludes budget."`
	Schema   string `json:"schema,omitempty" jsonschema:"Exact schema name, or omit for the default schema."`
	Table    string `json:"table,omitempty" jsonschema:"Exact root table or view name, or omit for the entire schema."`
	Depth    *int   `json:"depth,omitempty" jsonschema:"Number of foreign key hops within the schema. Requires table. Defaults to 1. Use 0 for the root alone."`
	Limit    int    `json:"limit,omitempty" jsonschema:"Maximum tables and views to inspect and maximum glossary matches to return."`
	Budget   int    `json:"budget,omitempty" jsonschema:"Estimated token budget for compact JSON. Requires table or glossary. Counts one token per UTF-8 byte and respects the connection byte limit."`
	Glossary string `json:"glossary,omitempty" jsonschema:"Search operator-approved business terms, synonyms and descriptions within the schema or table neighborhood. Requires budget. Check ambiguous, partial and truncated."`
}

func contextSchema() *jsonschema.Schema {
	full, err := jsonschema.For[catalog.Snapshot](nil)
	if err != nil {
		panic(err)
	}
	compact, err := jsonschema.For[catalog.Focused](nil)
	if err != nil {
		panic(err)
	}
	revision, err := jsonschema.For[sessionSnapshot](nil)
	if err != nil {
		panic(err)
	}
	delta, err := jsonschema.For[sessionDelta](nil)
	if err != nil {
		panic(err)
	}
	glossary, err := jsonschema.For[catalog.GlossaryResult](nil)
	if err != nil {
		panic(err)
	}
	return &jsonschema.Schema{Type: "object", OneOf: []*jsonschema.Schema{full, compact, glossary, revision, delta}}
}

func (t tools) snapshot(ctx context.Context, args contextArgs) (any, error) {
	depth := 1
	if args.Depth != nil {
		depth = *args.Depth
	}
	if args.Snapshot || args.Since != "" {
		return t.incremental(ctx, args, depth)
	}
	if args.Budget > 0 {
		ceiling, tooLarge := t.policy.resultLimit(0)
		opts := catalog.FocusOptions{Budget: min(int(ceiling), args.Budget)}
		if t.policy != nil {
			opts.Annotations = t.policy.annotations
		}
		var result any
		var err error
		if args.Glossary != "" {
			result, err = catalog.SearchGlossary(ctx, t.pool, args.Schema, args.Table, depth, args.Limit, args.Glossary, opts)
		} else {
			result, err = catalog.Focus(ctx, t.pool, args.Schema, args.Table, depth, args.Limit, opts)
		}
		if errors.Is(err, catalog.ErrBudget) || errors.Is(err, catalog.ErrGlossaryBudget) {
			if int(ceiling) <= args.Budget {
				return nil, tooLarge
			}
			if errors.Is(err, catalog.ErrGlossaryBudget) {
				return nil, toolError(catalog.ErrGlossaryBudget.Error())
			}
			return nil, toolError("context budget too small for focus table and primary key, increase budget")
		}
		if err != nil {
			return nil, errCatalog.causedBy(err)
		}
		return result, nil
	}
	result, err := catalog.Inspect(ctx, t.pool, args.Schema, args.Table, depth, args.Limit)
	if err != nil {
		return catalog.Snapshot{}, errCatalog.causedBy(err)
	}
	return result, nil
}

type joinArgs struct {
	Schema string `json:"schema,omitempty" jsonschema:"Optional common schema. If set, both table names are literal, including dots."`
	From   string `json:"from" jsonschema:"Starting table. Use schema.table to override the default schema."`
	To     string `json:"to" jsonschema:"Destination table. Use schema.table to override the default schema."`
}

func (t tools) join(ctx context.Context, args joinArgs) (catalog.JoinResult, error) {
	names := []string{args.From, args.To}
	if args.Schema != "" {
		names = []string{args.Schema, args.From, args.To}
	}
	from, to, err := catalog.JoinNames(t.pool.DefaultSchema(), names)
	if err != nil {
		return catalog.JoinResult{}, toolError("provide two valid JOIN endpoints")
	}
	result, err := catalog.FindJoins(ctx, t.pool, from, to)
	if errors.Is(err, catalog.ErrNoPath) {
		return catalog.JoinResult{}, toolError("no declared foreign key path between these tables").causedBy(err)
	}
	if err != nil {
		return catalog.JoinResult{}, errCatalog.causedBy(err)
	}
	return result, nil
}
