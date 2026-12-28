package db

import (
	"context"
	"errors"
)

// TableRead freezes the browser's generated SELECT and bound values without
// querying. Only the table builder can supply SQL for this execution path.
type TableRead struct {
	pool      Backend
	statement string
	args      []any
}

func (v TableQuery) FullRead(b Backend, schema, table string, cols []ColumnInfo) (*TableRead, error) {
	if _, ok := b.(*duckdbBackend); ok {
		return nil, errors.New("DuckDB requires a row limit")
	}
	if oracle, ok := b.(*oracleBackend); ok && oracle.schema == "SYS" {
		return nil, errors.New("Oracle SYS cannot enforce read-only transactions")
	}
	sql, args, err := v.Preview(b, schema, table, cols)
	if err != nil {
		return nil, err
	}
	return &TableRead{pool: b, statement: sql, args: args}, nil
}

// Stream reads all matches once, independently of the current page cursor.
// SQL Server must keep the generated ORDER BY on the outermost SELECT.
func (r *TableRead) Stream(ctx context.Context, consume func(*QueryResult) error) error {
	_, sqlServerTable := r.pool.(*sqlServer)
	_, err := streamRead(ctx, r.pool, r.statement, readOptions{args: r.args, orderedPage: sqlServerTable}, consume)
	return err
}
