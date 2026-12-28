package db

import (
	"context"
	"errors"
	"slices"
	"time"
)

const (
	streamBatchSize      = 256
	streamBatchBytes     = 1 << 20 // Flush wide results sooner, always keeping a row intact.
	interactiveLimit     = 1000
	interactiveBatchSize = 128
)

type queryReader interface {
	readQuery(context.Context, string, readOptions) (*QueryResult, error)
}

// ReadColumns uses the buffered zero-row limit, including for bound SQL.
// The read-only query runs, but no row is decoded into the result.
func ReadColumns(ctx context.Context, b Backend, sql string, args ...any) ([]string, error) {
	reader, ok := b.(queryReader)
	if !ok {
		return nil, errors.New("read-only queries unavailable for this driver")
	}
	r, err := reader.readQuery(ctx, sql, readOptions{args: args})
	if err != nil {
		return nil, err
	}
	return r.Columns, ctx.Err()
}

// ReadBatches uses the interactive result limit and progress callbacks with
// the same driver protections and separate arguments as StreamRead. Never
// fall back to interactive execution on a writable browser connection.
func ReadBatches(ctx context.Context, b Backend, sql string, args []any, emit func(*QueryResult) error) (*QueryResult, error) {
	reader, ok := b.(queryReader)
	if !ok {
		return nil, errors.New("read-only queries unavailable for this driver")
	}
	return reader.readQuery(ctx, sql, readOptions{limit: interactiveLimit, args: args, progress: emit})
}

// StreamRead executes one statement with the same protections as ReadQuery.
// It calls consume synchronously with bounded batches, or once with just the
// columns for an empty result. Treat batches as read-only. A zero limit reads
// all rows. The returned bool reports whether another row existed past limit.
func StreamRead(ctx context.Context, b Backend, sql string, limit int, consume func(*QueryResult) error, args ...any) (truncated bool, err error) {
	return streamRead(ctx, b, sql, readOptions{limit: limit, args: args}, consume)
}

func streamRead(ctx context.Context, b Backend, sql string, out readOptions, consume func(*QueryResult) error) (bool, error) {
	if out.limit < 0 || consume == nil {
		return false, errors.New("streaming requires a non-negative limit and a consumer")
	}
	reader, ok := b.(queryReader)
	if !ok {
		return false, errors.New("streaming unavailable for this driver")
	}
	sent := false
	out.consume = func(batch *QueryResult) error {
		sent = true
		return consume(batch)
	}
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
	// Interactive statements can write. Only the report consumer below
	// permits database/sql to cancel instead of closing a truncated cursor.
	progress func(*QueryResult) error

	limit       int
	consume     func(*QueryResult) error // read-only report batches
	labels      []string                 // original labels for SQL Server's derived table
	args        []any                    // bound separately from the statement text
	orderedPage bool                     // internally generated SELECT with a top-level ORDER BY
}

func (o readOptions) limited() bool {
	// A buffered ReadQuery with a zero limit requests only column metadata.
	return o.consume == nil || o.limit > 0
}

// scan shares the one-row lookahead between pgx and database/sql. The driver
// decodes only rows that will be delivered, never the lookahead row.
func (o readOptions) scan(ctx context.Context, next func() bool, r *QueryResult, scanRow func(*QueryResult) error) (*QueryResult, error) {
	remaining, size := o.limit, 0
	emit, batchSize := o.consume, streamBatchSize
	var last time.Time
	if o.progress != nil {
		emit, batchSize = o.progress, interactiveBatchSize
	}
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
		if emit == nil {
			continue
		}
		for _, v := range r.Rows[len(r.Rows)-1] {
			size += len(v)
		}
		// Deliver the first row immediately, then also flush on a slow
		// arrival so low-throughput queries needn't fill a whole batch.
		due := o.progress != nil && (last.IsZero() || time.Since(last) >= 50*time.Millisecond)
		if len(r.Rows) < batchSize && size < streamBatchBytes && !due {
			continue
		}
		// SQLite can discover numeric columns as new values arrive. Detach
		// mutable state before the consumer takes ownership of this batch.
		batch := r
		r = &QueryResult{Columns: batch.Columns, Numeric: slices.Clone(batch.Numeric)}
		if err := emit(batch); err != nil {
			return nil, err
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if o.progress != nil {
			last = time.Now()
		}
		size = 0
	}
	return r, nil
}
