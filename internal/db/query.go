package db

import (
	"context"
	"fmt"
	"strings"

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
}

func (r *QueryResult) IsNull(row, col int) bool {
	return row < len(r.Nulls) && col < len(r.Nulls[row]) && r.Nulls[row][col]
}

func (r *QueryResult) Summary() string {
	if len(r.Columns) == 0 && r.Command != "" {
		return r.Command
	}
	if r.Truncated {
		return fmt.Sprintf("%d rows shown · truncated", len(r.Rows))
	}
	if len(r.Rows) == 1 {
		return "1 row"
	}
	return fmt.Sprintf("%d rows", len(r.Rows))
}

func (pool *postgresBackend) CountRows(ctx context.Context, schema, table string) (int, error) {
	var count int
	err := pool.QueryRow(ctx, "SELECT COUNT(*) FROM "+pgx.Identifier{schema, table}.Sanitize()).Scan(&count)
	return count, err
}

// ReadQuery executes one statement in a server-enforced read-only transaction.
func (pool *postgresBackend) ReadQuery(ctx context.Context, sql string, limit int) (*QueryResult, error) {
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	// Stop receiving rows at the limit instead of draining an unbounded SELECT.
	queryCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	return query(queryCtx, tx, sql, limit, cancel)
}

// ExecuteQuery is used in the interactive editor, which also supports writes.
func (pool *postgresBackend) ExecuteQuery(ctx context.Context, sql string) (*QueryResult, error) {
	if pool.readOnly {
		return pool.ReadQuery(ctx, sql, 1000)
	}
	return query(ctx, pool, sql, 1000, nil)
}

type querier interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}

func query(ctx context.Context, q querier, sql string, limit int, stop context.CancelFunc, args ...any) (*QueryResult, error) {
	// Extended protocol accepts one statement and requests text for every type.
	rows, err := q.Query(ctx, sql, append([]any{pgx.QueryExecModeExec}, args...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	r := &QueryResult{Columns: []string{}}
	for _, f := range rows.FieldDescriptions() {
		r.Columns = append(r.Columns, f.Name)
		var numeric bool
		switch f.DataTypeOID {
		case pgtype.Int2OID, pgtype.Int4OID, pgtype.Int8OID, pgtype.NumericOID, pgtype.Float4OID, pgtype.Float8OID:
			numeric = true
		}
		r.Numeric = append(r.Numeric, numeric)
	}

	for rows.Next() {
		if len(r.Rows) == limit {
			r.Truncated = true
			if stop != nil {
				stop()
				return r, nil
			}
			// Let a write with RETURNING finish and propagate any server error.
			break
		}
		values := rows.RawValues()
		row := make([]string, len(values))
		nulls := make([]bool, len(values))
		for i, v := range values {
			nulls[i] = v == nil
			row[i] = string(v)
		}
		r.Rows = append(r.Rows, row)
		r.Nulls = append(r.Nulls, nulls)
	}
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
	sql := "SELECT * FROM " + pgx.Identifier{schema, table}.Sanitize()
	var keys []string
	for _, column := range columns {
		if column.IsPrimary {
			keys = append(keys, pgx.Identifier{column.Name}.Sanitize())
		}
	}
	if len(keys) > 0 {
		sql += " ORDER BY " + strings.Join(keys, ", ")
	}
	sql += fmt.Sprintf(" LIMIT %d OFFSET %d", size, page*size)
	return pool.ExecuteQuery(ctx, sql)
}
