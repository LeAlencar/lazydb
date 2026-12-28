package db

import (
	"context"

	"github.com/jackc/pgx/v5"
)

func (b *cockroachBackend) ListDatabases(ctx context.Context) ([]string, error) {
	return collect(ctx, b.Pool, `
		SELECT database_name FROM [SHOW DATABASES]
		ORDER BY database_name`, pgx.RowTo[string])
}

func (b *cockroachBackend) ListSchemas(ctx context.Context) ([]string, error) {
	return collect(ctx, b.Pool, `
		SELECT schema_name FROM information_schema.schemata
		WHERE schema_name NOT IN ('crdb_internal', 'information_schema', 'pg_catalog', 'pg_extension')
		  AND schema_name !~ '^pg_temp_'
		ORDER BY schema_name`, pgx.RowTo[string])
}

func (b *cockroachBackend) ListTables(ctx context.Context, schema string) ([]TableInfo, error) {
	return collect(ctx, b.Pool, `
		SELECT table_schema, table_name, table_type = 'VIEW'
		FROM information_schema.tables
		WHERE ($1::STRING = '' OR table_schema = $1)
		  AND table_type IN ('BASE TABLE', 'VIEW')
		  AND table_schema NOT IN ('crdb_internal', 'information_schema', 'pg_catalog', 'pg_extension')
		  AND table_schema !~ '^pg_temp_'
		ORDER BY table_schema, table_name`, pgx.RowToStructByPos[TableInfo], schema)
}

// A table without an explicit primary key has a hidden rowid. Omit hidden
// columns to match SELECT *, and never use just the visible subset of a
// composite key for ordered paging.
const cockroachColumnScope = `
	WITH pk AS (
		SELECT k.column_name FROM information_schema.table_constraints t
		JOIN information_schema.key_column_usage k
		  USING (table_schema, table_name, constraint_name)
		WHERE t.table_schema = $1 AND t.table_name = $2 AND t.constraint_type = 'PRIMARY KEY'
	), cols AS (
		SELECT c.column_name, c.crdb_sql_type, c.is_nullable, c.column_default, c.ordinal_position,
		       c.is_hidden, pk.column_name IS NOT NULL AS is_key,
		       bool_or(pk.column_name IS NOT NULL AND c.is_hidden = 'YES') OVER () AS hidden_key
		FROM information_schema.columns c LEFT JOIN pk ON pk.column_name = c.column_name
		WHERE c.table_schema = $1 AND c.table_name = $2
	)`

const cockroachColumns = cockroachColumnScope + `
	SELECT column_name, crdb_sql_type, is_nullable = 'YES', COALESCE(column_default, ''),
	       is_key AND NOT hidden_key
	FROM cols WHERE is_hidden = 'NO' ORDER BY ordinal_position`

const cockroachPageCatalog = cockroachColumnScope + `
	SELECT column_name, crdb_sql_type, is_key AND NOT hidden_key, true, is_nullable = 'YES'
	FROM cols WHERE is_hidden = 'NO' ORDER BY ordinal_position`

func (b *cockroachBackend) DescribeTable(ctx context.Context, schema, table string) ([]ColumnInfo, error) {
	return collect(ctx, b.Pool, cockroachColumns, pgx.RowToStructByPos[ColumnInfo], schema, table)
}

func (b *cockroachBackend) ListIndexes(ctx context.Context, schema, table string) ([]IndexInfo, error) {
	// STORING columns and implicit primary key suffixes are not index keys.
	return collect(ctx, b.Pool, `
		SELECT s.index_name, array_agg(s.column_name ORDER BY s.seq_in_index), s.non_unique = 'NO'
		FROM information_schema.statistics s
		JOIN information_schema.columns c USING (table_schema, table_name, column_name)
		WHERE s.table_schema = $1 AND s.table_name = $2
		  AND s."storing" = 'NO' AND s."implicit" = 'NO'
		GROUP BY s.index_name, s.non_unique
		HAVING bool_and(c.is_hidden = 'NO')
		ORDER BY s.index_name`, pgx.RowToStructByPos[IndexInfo], schema, table)
}

// Use the constraint's two parallel arrays. Constraint names alone are not
// unique across tables and the referenced index can use a different order.
const cockroachFK = `
	FROM pg_catalog.pg_constraint fk
	JOIN pg_catalog.pg_class child ON child.oid = fk.conrelid
	JOIN pg_catalog.pg_namespace cn ON cn.oid = child.relnamespace
	JOIN pg_catalog.pg_class parent ON parent.oid = fk.confrelid
	JOIN pg_catalog.pg_namespace pn ON pn.oid = parent.relnamespace
	CROSS JOIN LATERAL unnest(fk.conkey) WITH ORDINALITY AS k(num, pos)
	JOIN pg_catalog.pg_attribute src ON src.attrelid = child.oid AND src.attnum = k.num
	JOIN pg_catalog.pg_attribute dst ON dst.attrelid = parent.oid AND dst.attnum = fk.confkey[k.pos]
	WHERE fk.contype = 'f' AND `

func (b *cockroachBackend) ListForeignKeys(ctx context.Context, schema, table string) ([]ForeignKey, error) {
	return collect(ctx, b.Pool, `
		SELECT fk.conname, array_agg(src.attname::STRING ORDER BY k.pos), pn.nspname, parent.relname,
		       array_agg(dst.attname::STRING ORDER BY k.pos)`+cockroachFK+`
		cn.nspname = $1 AND child.relname = $2
		GROUP BY fk.conname, pn.nspname, parent.relname
		HAVING count(*) = max(array_length(fk.conkey, 1))
		ORDER BY fk.conname`, pgx.RowToStructByPos[ForeignKey], schema, table)
}

func (b *cockroachBackend) Incoming(ctx context.Context, schema, table string) ([]ForeignKey, error) {
	return collect(ctx, b.Pool, `
		SELECT fk.conname, array_agg(dst.attname::STRING ORDER BY k.pos), cn.nspname, child.relname,
		       array_agg(src.attname::STRING ORDER BY k.pos)`+cockroachFK+`
		pn.nspname = $1 AND parent.relname = $2
		GROUP BY fk.conname, cn.nspname, child.relname
		HAVING count(*) = max(array_length(fk.conkey, 1))
		ORDER BY cn.nspname, child.relname, fk.conname`, pgx.RowToStructByPos[ForeignKey], schema, table)
}
