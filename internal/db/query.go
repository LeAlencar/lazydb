package db

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// QueryResult keeps PostgreSQL's text representation, including exact decimals.
// A separate NULL bitmap distinguishes SQL NULL from empty strings and "NULL".
type QueryResult struct {
	Columns   []string
	Rows      [][]string
	Nulls     [][]bool
	Numeric   []bool
	Truncated bool
	Command   string
	binary    [][]binaryEncoding
}

// Limited returns a read-only view and whether this limit omitted any rows.
// The view also retains any truncation reported by the original producer.
func (r *QueryResult) Limited(limit int) (*QueryResult, bool) {
	if r == nil || limit <= 0 || len(r.Rows) <= limit {
		return r, false
	}
	out := *r
	out.Rows = r.Rows[:limit]
	out.Nulls = r.Nulls[:min(limit, len(r.Nulls))]
	out.binary = r.binary[:min(limit, len(r.binary))]
	out.Truncated = true
	return &out, true
}

// AppendBatch joins consecutive results from one ExecuteBatches call. Rows
// keep their original storage, including the optional per-cell BLOB flags.
func (r *QueryResult) AppendBatch(batch *QueryResult) {
	if batch.binary != nil && r.binary == nil {
		r.binary = make([][]binaryEncoding, len(r.Rows))
	}
	if r.binary != nil {
		if batch.binary == nil {
			r.binary = append(r.binary, make([][]binaryEncoding, len(batch.Rows))...)
		} else {
			r.binary = append(r.binary, batch.binary...)
		}
	}
	r.Rows = append(r.Rows, batch.Rows...)
	r.Nulls = append(r.Nulls, batch.Nulls...)
	r.Numeric = batch.Numeric
	r.Command, r.Truncated = batch.Command, batch.Truncated
}

// IsBinary reports cells whose formatted text cannot safely be bound back
// to the database. SQLite permits BLOB values even in declared TEXT columns.
func (r *QueryResult) IsBinary(row, col int) bool {
	return row >= 0 && row < len(r.binary) && col >= 0 && col < len(r.binary[row]) && r.binary[row][col] != 0
}

func (r *QueryResult) IsNull(row, col int) bool {
	return row < len(r.Nulls) && col < len(r.Nulls[row]) && r.Nulls[row][col]
}

// RowCountLabel formats a count for status lines and export receipts.
func RowCountLabel(n int) string {
	if n == 1 {
		return "1 row"
	}
	return fmt.Sprintf("%d rows", n)
}

func (r *QueryResult) Summary() string {
	if len(r.Columns) == 0 && r.Command != "" {
		return r.Command
	}
	label := RowCountLabel(len(r.Rows))
	if r.Truncated {
		return label + " shown · truncated"
	}
	return label
}

func (pool *postgresBackend) CountRows(ctx context.Context, schema, table string) (int, error) {
	var count int
	err := pool.QueryRow(ctx, "SELECT COUNT(*) FROM "+pgx.Identifier{schema, table}.Sanitize()).Scan(&count)
	return count, err
}

// ReadQuery executes one statement in a server-enforced read-only transaction.
func (pool *postgresBackend) ReadQuery(ctx context.Context, sql string, limit int) (*QueryResult, error) {
	return pool.readQuery(ctx, sql, readOptions{limit: limit})
}

func (pool *postgresBackend) readQuery(ctx context.Context, sql string, out readOptions) (*QueryResult, error) {
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if out.orderedPage {
		// LIMIT already bounds this cursor to the page plus one. Drain it
		// normally so a truncated page does not cancel the pooled connection.
		return out.query(ctx, tx, sql, nil)
	}
	// Stop receiving rows at the limit instead of draining an unbounded SELECT.
	queryCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	return out.query(queryCtx, tx, sql, cancel)
}

// ExecuteQuery is used in the interactive editor, which also supports writes.
func (pool *postgresBackend) ExecuteQuery(ctx context.Context, sql string) (*QueryResult, error) {
	return pool.ExecuteBatches(ctx, sql, nil)
}

func (pool *postgresBackend) ExecuteBatches(ctx context.Context, sql string, emit func(*QueryResult) error) (*QueryResult, error) {
	out := readOptions{limit: interactiveLimit, progress: emit}
	if pool.readOnly {
		return pool.readQuery(ctx, sql, out)
	}
	return out.query(ctx, pool, sql, nil)
}

type querier interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}

func query(ctx context.Context, q querier, sql string, limit int, stop context.CancelFunc, args ...any) (*QueryResult, error) {
	return readOptions{limit: limit, args: args}.query(ctx, q, sql, stop)
}

func (out readOptions) query(ctx context.Context, q querier, sql string, stop context.CancelFunc) (*QueryResult, error) {
	// Extended protocol accepts one statement and requests text for every type.
	rows, err := q.Query(ctx, sql, append([]any{pgx.QueryExecModeExec}, out.args...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	r := &QueryResult{Columns: []string{}}
	var encodings []binaryEncoding
	for i, f := range rows.FieldDescriptions() {
		r.Columns = append(r.Columns, f.Name)
		if out.consume != nil && f.DataTypeOID == pgtype.ByteaOID {
			if encodings == nil {
				encodings = make([]binaryEncoding, len(rows.FieldDescriptions()))
			}
			encodings[i] = postgresBytea
		}
		var numeric bool
		switch f.DataTypeOID {
		case pgtype.Int2OID, pgtype.Int4OID, pgtype.Int8OID, pgtype.NumericOID, pgtype.Float4OID, pgtype.Float8OID:
			numeric = true
		}
		r.Numeric = append(r.Numeric, numeric)
	}

	r, err = out.scan(ctx, rows.Next, r, func(r *QueryResult) error {
		values := rows.RawValues()
		row := make([]string, len(values))
		nulls := make([]bool, len(values))
		for i, v := range values {
			nulls[i] = v == nil
			row[i] = string(v)
		}
		r.Rows = append(r.Rows, row)
		r.Nulls = append(r.Nulls, nulls)
		if encodings != nil {
			r.binary = append(r.binary, encodings)
		}
		return nil
	})
	if stop != nil && (err != nil || r.Truncated) {
		stop()
		return r, err
	}
	if err != nil {
		return nil, err
	}
	// Let a write with RETURNING finish and propagate any server error.
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	r.Command = rows.CommandTag().String()
	return r, nil
}

// TablePage quotes every identifier, including embedded quotes. Use all primary
// key columns for stable pages when PostgreSQL exposes a primary key.
func (pool *postgresBackend) TablePage(ctx context.Context, schema, table string, columns []ColumnInfo, size, page int) (*QueryResult, error) {
	return TableQuery{}.Page(ctx, pool, schema, table, columns, size, page)
}
