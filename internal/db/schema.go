package db

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type TableInfo struct {
	Schema string `json:"schema"`
	Name   string `json:"name"`
	IsView bool   `json:"is_view"`
}

type ColumnInfo struct {
	Name       string `json:"name"`
	DataType   string `json:"type"`
	IsNullable bool   `json:"nullable"`
	Default    string `json:"default"`
	IsPrimary  bool   `json:"primary_key"`
}

type IndexInfo struct {
	Name     string   `json:"name"`
	Columns  []string `json:"columns"`
	IsUnique bool     `json:"unique"`
}

type ForeignKey struct {
	Name       string   `json:"name"`
	Columns    []string `json:"columns"`
	Schema     string   `json:"target_schema"`
	Table      string   `json:"target_table"`
	References []string `json:"target_columns"`
}

func collect[T any](ctx context.Context, pool *pgxpool.Pool, sql string, scan pgx.RowToFunc[T], args ...any) ([]T, error) {
	rows, err := pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scan)
}

func (pool *postgresBackend) ListDatabases(ctx context.Context) ([]string, error) {
	return collect(ctx, pool.Pool, `
		SELECT datname FROM pg_database
		WHERE datallowconn AND NOT datistemplate AND has_database_privilege(datname, 'CONNECT')
		ORDER BY datname`, pgx.RowTo[string])
}

func (pool *postgresBackend) ListSchemas(ctx context.Context) ([]string, error) {
	return collect(ctx, pool.Pool, `
		SELECT schema_name FROM information_schema.schemata
		WHERE schema_name !~ '^pg_' AND schema_name <> 'information_schema'
		ORDER BY schema_name`, pgx.RowTo[string])
}

// ListTables lists visible tables and views. An empty schema selects all user schemas.
func (pool *postgresBackend) ListTables(ctx context.Context, schema string) ([]TableInfo, error) {
	return collect(ctx, pool.Pool, `
		SELECT table_schema, table_name, table_type = 'VIEW'
		FROM information_schema.tables
		WHERE ($1::text = '' OR table_schema = $1)
		  AND table_schema !~ '^pg_' AND table_schema <> 'information_schema'
		ORDER BY table_schema, table_name`, pgx.RowToStructByPos[TableInfo], schema)
}

func (pool *postgresBackend) DescribeTable(ctx context.Context, schema, table string) ([]ColumnInfo, error) {
	return collect(ctx, pool.Pool, `
		SELECT c.column_name, format_type(a.atttypid, a.atttypmod),
		       c.is_nullable = 'YES', COALESCE(c.column_default, ''),
		       EXISTS (SELECT 1 FROM pg_constraint pk WHERE pk.conrelid = t.oid
		               AND pk.contype = 'p' AND a.attnum = ANY(pk.conkey))
		FROM information_schema.columns c
		JOIN pg_namespace n ON n.nspname = c.table_schema
		JOIN pg_class t ON t.relnamespace = n.oid AND t.relname = c.table_name
		JOIN pg_attribute a ON a.attrelid = t.oid AND a.attname = c.column_name
		WHERE c.table_schema = $1 AND c.table_name = $2
		ORDER BY c.ordinal_position`, pgx.RowToStructByPos[ColumnInfo], schema, table)
}

func (pool *postgresBackend) ListIndexes(ctx context.Context, schema, table string) ([]IndexInfo, error) {
	return collect(ctx, pool.Pool, `
		SELECT i.relname, ARRAY(
			SELECT COALESCE(a.attname::text, pg_get_indexdef(i.oid, k, true))
			FROM generate_series(1, ix.indnatts) k
			LEFT JOIN pg_attribute a ON a.attrelid = t.oid AND a.attnum = ix.indkey[k-1]
			ORDER BY k
		), ix.indisunique
		FROM pg_index ix
		JOIN pg_class t ON t.oid = ix.indrelid
		JOIN pg_class i ON i.oid = ix.indexrelid
		JOIN pg_namespace n ON n.oid = t.relnamespace
		WHERE n.nspname = $1 AND t.relname = $2
		ORDER BY i.relname`, pgx.RowToStructByPos[IndexInfo], schema, table)
}

// ListForeignKeys keeps composite join columns paired in constraint order.
func (pool *postgresBackend) ListForeignKeys(ctx context.Context, schema, table string) ([]ForeignKey, error) {
	return collect(ctx, pool.Pool, `
		SELECT fk.conname,
		       ARRAY(SELECT a.attname::text FROM unnest(fk.conkey) WITH ORDINALITY k(num, pos)
		             JOIN pg_attribute a ON a.attrelid = t.oid AND a.attnum = k.num ORDER BY k.pos),
		       rn.nspname, rt.relname,
		       ARRAY(SELECT a.attname::text FROM unnest(fk.confkey) WITH ORDINALITY k(num, pos)
		             JOIN pg_attribute a ON a.attrelid = rt.oid AND a.attnum = k.num ORDER BY k.pos)
		FROM pg_constraint fk
		JOIN pg_class t ON t.oid = fk.conrelid
		JOIN pg_namespace n ON n.oid = t.relnamespace
		JOIN pg_class rt ON rt.oid = fk.confrelid
		JOIN pg_namespace rn ON rn.oid = rt.relnamespace
		WHERE fk.contype = 'f' AND n.nspname = $1 AND t.relname = $2
		ORDER BY fk.conname`, pgx.RowToStructByPos[ForeignKey], schema, table)
}
