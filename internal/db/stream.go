package db

import (
	"context"
	"errors"
	"slices"
)

const (
	streamBatchSize  = 256
	streamBatchBytes = 1 << 20 // Flush wide results sooner, always keeping a row intact.
)

// StreamRead executes one statement with the same protections as ReadQuery.
// It calls consume synchronously with bounded batches, or once with just the
// columns for an empty result. Treat batches as read-only. A zero limit reads
// all rows. The returned bool reports whether another row existed past limit.
func StreamRead(ctx context.Context, b Backend, sql string, limit int, consume func(*QueryResult) error, args ...any) (truncated bool, err error) {
	if limit < 0 || consume == nil {
		return false, errors.New("streaming requires a non-negative limit and a consumer")
	}
	reader, ok := b.(interface {
		readQuery(context.Context, string, readOptions) (*QueryResult, error)
	})
	if !ok {
		return false, errors.New("streaming unavailable for this driver")
	}
	sent := false
	out := readOptions{limit: limit, args: args, consume: func(batch *QueryResult) error {
		sent = true
		return consume(batch)
	}}
	// The driver closes its cursor and checks for errors before we deliver
	// the final partial batch (or the columns of an empty result).
	r, err := reader.readQuery(ctx, sql, out)
	if err != nil {
		return false, err
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if !sent || len(r.Rows) > 0 {
		if err := consume(r); err != nil {
			return false, err
		}
	}
	return r.Truncated, ctx.Err()
}

type readOptions struct {
	limit   int
	consume func(*QueryResult) error // nil keeps all requested rows in one result
	labels  []string                 // original labels for SQL Server's derived table
	args    []any                    // bound separately from the statement text
}

func (o readOptions) limited() bool {
	// A buffered ReadQuery with a zero limit requests only column metadata.
	return o.consume == nil || o.limit > 0
}

// scan shares the one-row lookahead between pgx and database/sql. The driver
// decodes only rows that will be delivered, never the lookahead row.
func (o readOptions) scan(ctx context.Context, next func() bool, r *QueryResult, scanRow func(*QueryResult) error) (*QueryResult, error) {
	remaining, size := o.limit, 0
	for next() {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if remaining <= 0 && o.limited() {
			r.Truncated = true
			break
		}
		if err := scanRow(r); err != nil {
			return nil, err
		}
		if remaining > 0 {
			remaining--
		}
		if o.consume == nil {
			continue
		}
		for _, v := range r.Rows[len(r.Rows)-1] {
			size += len(v)
		}
		if len(r.Rows) < streamBatchSize && size < streamBatchBytes {
			continue
		}
		if err := o.consume(r); err != nil {
			return nil, err
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		// SQLite can discover numeric columns as new values arrive.
		r = &QueryResult{Columns: r.Columns, Numeric: slices.Clone(r.Numeric)}
		size = 0
	}
	return r, nil
}
