package db

import (
	"context"
	"errors"
	"slices"

	"github.com/jackc/pgx/v5"
)

const postgresIncoming = `
	SELECT fk.conname,
	       ARRAY(SELECT a.attname::text FROM unnest(fk.confkey) WITH ORDINALITY k(num, pos)
	             JOIN pg_attribute a ON a.attrelid = p.oid AND a.attnum = k.num ORDER BY k.pos),
	       cn.nspname, c.relname,
	       ARRAY(SELECT a.attname::text FROM unnest(fk.conkey) WITH ORDINALITY k(num, pos)
	             JOIN pg_attribute a ON a.attrelid = c.oid AND a.attnum = k.num ORDER BY k.pos)
	FROM pg_constraint fk
	JOIN pg_class p ON p.oid = fk.confrelid
	JOIN pg_namespace pn ON pn.oid = p.relnamespace
	JOIN pg_class c ON c.oid = fk.conrelid
	JOIN pg_namespace cn ON cn.oid = c.relnamespace
	WHERE fk.contype = 'f' AND pn.nspname = $1 AND p.relname = $2
	ORDER BY cn.nspname, c.relname, fk.conname`

const mysqlIncoming = `
	SELECT CONSTRAINT_NAME, REFERENCED_COLUMN_NAME, TABLE_SCHEMA, TABLE_NAME, COLUMN_NAME
	FROM information_schema.KEY_COLUMN_USAGE
	WHERE REFERENCED_TABLE_SCHEMA = ? AND REFERENCED_TABLE_NAME = ?
	ORDER BY TABLE_SCHEMA, TABLE_NAME, CONSTRAINT_NAME, ORDINAL_POSITION`

const sqlServerIncoming = `
	SELECT fk.name, pc.name, SCHEMA_NAME(c.schema_id), c.name, cc.name
	FROM sys.foreign_keys fk
	JOIN sys.foreign_key_columns k ON fk.object_id = k.constraint_object_id
	JOIN sys.tables p ON p.object_id = k.referenced_object_id
	JOIN sys.tables c ON c.object_id = k.parent_object_id
	JOIN sys.columns pc ON pc.object_id = p.object_id AND pc.column_id = k.referenced_column_id
	JOIN sys.columns cc ON cc.object_id = c.object_id AND cc.column_id = k.parent_column_id
	WHERE SCHEMA_NAME(p.schema_id) = @p1 AND p.name = @p2
	ORDER BY SCHEMA_NAME(c.schema_id), c.name, fk.name, k.constraint_column_id`

const oracleIncoming = `
	SELECT fk.CONSTRAINT_NAME, p.COLUMN_NAME, fk.OWNER, fk.TABLE_NAME, c.COLUMN_NAME
	FROM SYS.ALL_CONSTRAINTS fk
	JOIN SYS.ALL_CONS_COLUMNS p ON p.OWNER = fk.R_OWNER AND p.CONSTRAINT_NAME = fk.R_CONSTRAINT_NAME
	JOIN SYS.ALL_CONS_COLUMNS c ON c.OWNER = fk.OWNER AND c.CONSTRAINT_NAME = fk.CONSTRAINT_NAME
	                          AND c.POSITION = p.POSITION
	WHERE fk.CONSTRAINT_TYPE = 'R' AND p.OWNER = :1 AND p.TABLE_NAME = :2
	ORDER BY fk.OWNER, fk.TABLE_NAME, fk.CONSTRAINT_NAME, c.POSITION`

// SQLite foreign keys stay within one schema. Resolve omitted target columns
// by primary key position and explicit names using SQLite's identifier casing.
const sqliteIncoming = `
	SELECT 'fk_' || f.id, COALESCE(p.name, ''), t.schema, t.name, f."from"
	FROM pragma_table_list t
	CROSS JOIN pragma_foreign_key_list(t.name, t.schema) f
	LEFT JOIN pragma_table_xinfo(?2, ?1) p
	  ON p.name = f."to" COLLATE NOCASE OR (f."to" IS NULL AND p.pk = f.seq + 1)
	WHERE t.schema = ?1 COLLATE NOCASE AND t.type = 'table'
	  AND f."table" = ?2 COLLATE NOCASE
	ORDER BY t.name, f.id, f.seq`

// Incoming returns one reversed foreign key per constraint referencing the
// given parent. Columns are on the parent, References on the named child.
func Incoming(ctx context.Context, b Backend, schema, table string) ([]ForeignKey, error) {
	var pool SQLQuerier
	var stmt string
	switch b := b.(type) {
	case *postgresBackend:
		return collect(ctx, b.Pool, postgresIncoming, pgx.RowToStructByPos[ForeignKey], schema, table)
	case *mysqlBackend:
		pool, stmt = b.pool, mysqlIncoming
	case *sqlServer:
		pool, stmt = b.db, sqlServerIncoming
	case *oracleBackend:
		pool, stmt = b.pool, oracleIncoming
	case *sqliteBackend:
		pool, stmt = b.db, sqliteIncoming
	default:
		return nil, errors.New("incoming foreign keys unavailable for this driver")
	}
	rows, err := pool.QueryContext(ctx, stmt, schema, table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	keys := []ForeignKey{}
	var current *ForeignKey
	for rows.Next() {
		var name, parent, childSchema, childTable, child string
		if err := rows.Scan(&name, &parent, &childSchema, &childTable, &child); err != nil {
			return nil, err
		}
		// Constraint names can repeat across tables, even in the same schema.
		if current == nil || current.Schema != childSchema || current.Table != childTable || current.Name != name {
			keys = append(keys, ForeignKey{Name: name, Schema: childSchema, Table: childTable})
			current = &keys[len(keys)-1]
		}
		current.Columns = append(current.Columns, parent)
		current.References = append(current.References, child)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return keys, nil
}

// ChildQuery binds the selected parent row to a key returned by Incoming.
// An unusable component must never turn a composite key into a partial filter.
func ChildQuery(key ForeignKey, row *QueryResult, index int) (TableQuery, error) {
	if row == nil || index < 0 || index >= len(row.Rows) {
		return TableQuery{}, errors.New("no parent row selected")
	}
	if slices.Contains(key.Columns, "") || slices.Contains(key.References, "") {
		return TableQuery{}, errors.New("incomplete foreign key")
	}
	values := make([]string, len(key.Columns))
	for i, name := range key.Columns {
		col := slices.Index(row.Columns, name)
		if col < 0 || col >= len(row.Rows[index]) {
			return TableQuery{}, errors.New("missing parent key column")
		}
		if slices.Contains(row.Columns[col+1:], name) {
			return TableQuery{}, errors.New("ambiguous parent key column")
		}
		if row.IsNull(index, col) || row.IsBinary(index, col) {
			return TableQuery{}, errors.New("cannot follow a NULL or binary parent key")
		}
		values[i] = row.Rows[index][col]
	}
	return ParentQuery(key, values)
}
