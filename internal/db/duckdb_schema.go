package db

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

func duckRows[T any](ctx context.Context, db *sql.DB, query string, scan func(*sql.Rows, *T) error, args ...any) ([]T, error) {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []T{}
	for rows.Next() {
		var item T
		if err := scan(rows, &item); err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	return result, rows.Err()
}

func (d *duckdbBackend) ListDatabases(ctx context.Context) ([]string, error) {
	return duckRows(ctx, d.db, "SELECT current_database()", func(r *sql.Rows, name *string) error {
		return r.Scan(name)
	})
}

func (d *duckdbBackend) ListSchemas(ctx context.Context) ([]string, error) {
	return duckRows(ctx, d.db, `
		SELECT schema_name FROM duckdb_schemas()
		WHERE database_name = current_database() AND (NOT internal OR schema_name = 'main')
		ORDER BY schema_name`, func(r *sql.Rows, name *string) error {
		return r.Scan(name)
	})
}

func (d *duckdbBackend) ListTables(ctx context.Context, schema string) ([]TableInfo, error) {
	return duckRows(ctx, d.db, `
		SELECT table_schema, table_name, table_type = 'VIEW'
		FROM information_schema.tables
		WHERE table_catalog = current_database() AND (? = '' OR table_schema = ?)
		ORDER BY table_schema, table_name`, func(r *sql.Rows, t *TableInfo) error {
		return r.Scan(&t.Schema, &t.Name, &t.IsView)
	}, schema, schema)
}

// Use the same primary key and nullability information for the browser and
// continuation tokens. Views have no primary key and cannot be token-paged.
const duckColumns = `
	FROM duckdb_columns() c
	LEFT JOIN duckdb_constraints() pk
	  ON c.database_oid = pk.database_oid AND c.table_oid = pk.table_oid
	     AND pk.constraint_type = 'PRIMARY KEY'
	WHERE c.database_name = current_database() AND c.schema_name = ? AND c.table_name = ?
	ORDER BY c.column_index`

const duckPrimary = `COALESCE(list_contains(pk.constraint_column_names, c.column_name), false)`
const duckPageColumns = `SELECT c.column_name, c.data_type, ` + duckPrimary + `, false, c.is_nullable` + duckColumns

func (d *duckdbBackend) DescribeTable(ctx context.Context, schema, table string) ([]ColumnInfo, error) {
	return duckRows(ctx, d.db, `
		SELECT c.column_name, c.data_type, c.is_nullable, COALESCE(c.column_default, ''),
		       `+duckPrimary+duckColumns, func(r *sql.Rows, c *ColumnInfo) error {
		return r.Scan(&c.Name, &c.DataType, &c.IsNullable, &c.Default, &c.IsPrimary)
	}, schema, table)
}

// duckdb-go returns a VARCHAR[] as []any. Keep composite keys in catalog
// order and never split names at commas or spaces.
type duckNames []string

func (n *duckNames) Scan(value any) error {
	items, ok := value.([]any)
	if !ok {
		return errors.New("expected a DuckDB name list")
	}
	*n = make([]string, len(items))
	for i, item := range items {
		name, ok := item.(string)
		if !ok {
			return errors.New("expected a DuckDB name")
		}
		(*n)[i] = name
	}
	return nil
}

func (d *duckdbBackend) ListIndexes(ctx context.Context, schema, table string) ([]IndexInfo, error) {
	return duckRows(ctx, d.db, `
		SELECT index_name, is_unique, COALESCE(try_cast(expressions AS VARCHAR[]), [])
		FROM duckdb_indexes()
		WHERE database_name = current_database() AND schema_name = ? AND table_name = ?
		ORDER BY index_name`, func(r *sql.Rows, idx *IndexInfo) error {
		if err := r.Scan(&idx.Name, &idx.IsUnique, (*duckNames)(&idx.Columns)); err != nil {
			return err
		}
		for i, term := range idx.Columns {
			if len(term) >= 2 && term[0] == '"' && term[len(term)-1] == '"' {
				idx.Columns[i] = strings.ReplaceAll(term[1:len(term)-1], `""`, `"`)
			}
		}
		return nil
	}, schema, table)
}

func (d *duckdbBackend) ListForeignKeys(ctx context.Context, schema, table string) ([]ForeignKey, error) {
	return d.foreignKeys(ctx, schema, table, false)
}

func (d *duckdbBackend) Incoming(ctx context.Context, schema, table string) ([]ForeignKey, error) {
	return d.foreignKeys(ctx, schema, table, true)
}

func (d *duckdbBackend) foreignKeys(ctx context.Context, schema, table string, reverse bool) ([]ForeignKey, error) {
	// DuckDB foreign keys stay within one schema.
	filter := "table_name = ?"
	if reverse {
		filter = "referenced_table = ?"
	}
	return duckRows(ctx, d.db, `
		SELECT constraint_name, table_name, referenced_table, constraint_column_names, referenced_column_names
		FROM duckdb_constraints()
		WHERE database_name = current_database() AND schema_name = ?
		  AND constraint_type = 'FOREIGN KEY' AND `+filter+`
		ORDER BY table_name, constraint_index`, func(r *sql.Rows, key *ForeignKey) error {
		var child string
		if err := r.Scan(&key.Name, &child, &key.Table, (*duckNames)(&key.Columns), (*duckNames)(&key.References)); err != nil {
			return err
		}
		key.Schema = schema
		if reverse {
			key.Table, key.Columns, key.References = child, key.References, key.Columns
		}
		return nil
	}, schema, table)
}
