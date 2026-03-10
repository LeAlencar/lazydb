package db

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"
)

// QueryResult holds columns and rows from an executed query.
type QueryResult struct {
	Columns []string
	Rows    [][]string
}

// CountRows returns the total number of rows in a table.
func CountRows(ctx context.Context, pool *pgxpool.Pool, schema, table string) (int, error) {
	var count int
	query := fmt.Sprintf(`SELECT COUNT(*) FROM "%s"."%s"`, schema, table)
	err := pool.QueryRow(ctx, query).Scan(&count)
	return count, err
}

// ExecuteQuery runs arbitrary SQL and returns columns + rows as strings.
func ExecuteQuery(ctx context.Context, pool *pgxpool.Pool, sql string) (*QueryResult, error) {
	rows, err := pool.Query(ctx, sql)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	fields := rows.FieldDescriptions()
	cols := make([]string, len(fields))
	for i, f := range fields {
		cols[i] = string(f.Name)
	}

	var result [][]string
	for rows.Next() {
		vals, err := rows.Values()
		if err != nil {
			return nil, err
		}
		row := make([]string, len(vals))
		for i, v := range vals {
			row[i] = fmt.Sprintf("%v", v)
		}
		result = append(result, row)
	}

	return &QueryResult{Columns: cols, Rows: result}, rows.Err()
}
