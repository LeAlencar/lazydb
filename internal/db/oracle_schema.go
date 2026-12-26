package db

import (
	"context"
	"database/sql"
	"strings"
)

const oracleVisibleTables = `
	FROM SYS.ALL_OBJECTS
	WHERE OBJECT_TYPE IN ('TABLE', 'VIEW') AND SUBOBJECT_NAME IS NULL`

const oracleUserObjects = " AND (ORACLE_MAINTAINED = 'N' OR OWNER = USER)"

func (b *oracleBackend) ListSchemas(ctx context.Context) ([]string, error) {
	// Include the connected user's schema even when it is empty.
	rows, err := b.pool.QueryContext(ctx, "SELECT OWNER"+oracleVisibleTables+oracleUserObjects+`
		UNION SELECT USER FROM SYS.DUAL ORDER BY 1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	names := []string{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		names = append(names, name)
	}
	return names, rows.Err()
}

func (b *oracleBackend) ListTables(ctx context.Context, schema string) ([]TableInfo, error) {
	// Omit Oracle-maintained objects from the browser, but allow explicitly
	// requested schemas such as SYS to expose their accessible views.
	filter := oracleUserObjects
	var args []any
	if schema != "" {
		filter = " AND OWNER = :1"
		args = append(args, schema)
	}
	rows, err := b.pool.QueryContext(ctx, "SELECT OWNER, OBJECT_NAME, OBJECT_TYPE"+oracleVisibleTables+filter+
		" ORDER BY OWNER, OBJECT_NAME", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	tables := []TableInfo{}
	for rows.Next() {
		var table TableInfo
		var kind string
		if err := rows.Scan(&table.Schema, &table.Name, &kind); err != nil {
			return nil, err
		}
		table.IsView = kind == "VIEW"
		tables = append(tables, table)
	}
	return tables, rows.Err()
}

func (b *oracleBackend) DescribeTable(ctx context.Context, schema, table string) ([]ColumnInfo, error) {
	// DATA_DEFAULT is a nullable LONG. Read it directly, without applying
	// string functions or NVL to it on the server.
	rows, err := b.pool.QueryContext(ctx, `
		SELECT c.COLUMN_NAME, c.DATA_TYPE || CASE
			WHEN c.DATA_TYPE IN ('VARCHAR2', 'CHAR') THEN
				'(' || c.CHAR_COL_DECL_LENGTH || CASE WHEN c.CHAR_USED='C' THEN ' CHAR' END || ')'
			WHEN c.DATA_TYPE IN ('NVARCHAR2', 'NCHAR') THEN '(' || c.CHAR_LENGTH || ')'
			WHEN c.DATA_TYPE = 'RAW' THEN '(' || c.DATA_LENGTH || ')'
			WHEN c.DATA_TYPE = 'NUMBER' AND c.DATA_PRECISION IS NOT NULL THEN
				'(' || c.DATA_PRECISION || CASE WHEN c.DATA_SCALE <> 0 THEN ',' || c.DATA_SCALE END || ')'
			END, c.NULLABLE,
			CASE WHEN EXISTS (
				SELECT 1 FROM SYS.ALL_CONSTRAINTS pk
				JOIN SYS.ALL_CONS_COLUMNS k ON k.OWNER=pk.OWNER AND k.CONSTRAINT_NAME=pk.CONSTRAINT_NAME
				WHERE pk.CONSTRAINT_TYPE='P' AND pk.OWNER=c.OWNER AND pk.TABLE_NAME=c.TABLE_NAME
				  AND k.COLUMN_NAME=c.COLUMN_NAME
			) THEN 'Y' ELSE 'N' END, c.DATA_DEFAULT
		FROM SYS.ALL_TAB_COLUMNS c
		WHERE c.OWNER=:1 AND c.TABLE_NAME=:2
		ORDER BY c.COLUMN_ID`, schema, table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	columns := []ColumnInfo{}
	for rows.Next() {
		var col ColumnInfo
		var nullable, primary string
		var def sql.NullString
		if err := rows.Scan(&col.Name, &col.DataType, &nullable, &primary, &def); err != nil {
			return nil, err
		}
		col.IsNullable = nullable == "Y"
		col.IsPrimary = primary == "Y"
		col.Default = strings.TrimSpace(def.String)
		columns = append(columns, col)
	}
	return columns, rows.Err()
}

func (b *oracleBackend) ListIndexes(ctx context.Context, schema, table string) ([]IndexInfo, error) {
	rows, err := b.pool.QueryContext(ctx, `
		SELECT i.OWNER, i.INDEX_NAME, i.UNIQUENESS, c.COLUMN_NAME
		FROM SYS.ALL_INDEXES i
		JOIN SYS.ALL_IND_COLUMNS c ON c.INDEX_OWNER=i.OWNER AND c.INDEX_NAME=i.INDEX_NAME
		WHERE i.TABLE_OWNER=:1 AND i.TABLE_NAME=:2
		ORDER BY i.OWNER, i.INDEX_NAME, c.COLUMN_POSITION`, schema, table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	indexes := []IndexInfo{}
	var lastOwner string
	for rows.Next() {
		var owner, name, unique, col string
		if err := rows.Scan(&owner, &name, &unique, &col); err != nil {
			return nil, err
		}
		if len(indexes) == 0 || owner != lastOwner || name != indexes[len(indexes)-1].Name {
			indexes = append(indexes, IndexInfo{Name: name, IsUnique: unique == "UNIQUE"})
			lastOwner = owner
		}
		idx := &indexes[len(indexes)-1]
		idx.Columns = append(idx.Columns, col)
	}
	return indexes, rows.Err()
}

func (b *oracleBackend) ListForeignKeys(ctx context.Context, schema, table string) ([]ForeignKey, error) {
	rows, err := b.pool.QueryContext(ctx, `
		SELECT fk.CONSTRAINT_NAME, src.COLUMN_NAME, dst.OWNER, dst.TABLE_NAME, dst.COLUMN_NAME
		FROM SYS.ALL_CONSTRAINTS fk
		JOIN SYS.ALL_CONS_COLUMNS src
		  ON src.OWNER=fk.OWNER AND src.CONSTRAINT_NAME=fk.CONSTRAINT_NAME
		JOIN SYS.ALL_CONS_COLUMNS dst
		  ON dst.OWNER=fk.R_OWNER AND dst.CONSTRAINT_NAME=fk.R_CONSTRAINT_NAME
		 AND dst.POSITION=src.POSITION
		WHERE fk.CONSTRAINT_TYPE='R' AND fk.OWNER=:1 AND fk.TABLE_NAME=:2
		ORDER BY fk.CONSTRAINT_NAME, src.POSITION`, schema, table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	keys := []ForeignKey{}
	for rows.Next() {
		var key ForeignKey
		var from, to string
		if err := rows.Scan(&key.Name, &from, &key.Schema, &key.Table, &to); err != nil {
			return nil, err
		}
		if len(keys) == 0 || keys[len(keys)-1].Name != key.Name {
			keys = append(keys, key)
		}
		k := &keys[len(keys)-1]
		k.Columns = append(k.Columns, from)
		k.References = append(k.References, to)
	}
	return keys, rows.Err()
}
