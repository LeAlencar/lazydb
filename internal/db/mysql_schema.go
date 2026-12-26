package db

import (
	"context"
	"database/sql"
)

const mysqlSystemSchemas = "('mysql','sys','performance_schema','information_schema')"

// MySQL and MariaDB use database and schema as synonyms.
func (b *mysqlBackend) ListDatabases(ctx context.Context) ([]string, error) {
	return b.ListSchemas(ctx)
}

func (b *mysqlBackend) ListSchemas(ctx context.Context) ([]string, error) {
	rows, err := b.pool.QueryContext(ctx, `
		SELECT SCHEMA_NAME FROM information_schema.SCHEMATA
		WHERE SCHEMA_NAME NOT IN `+mysqlSystemSchemas+`
		ORDER BY SCHEMA_NAME`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []string{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		result = append(result, name)
	}
	return result, rows.Err()
}

func (b *mysqlBackend) ListTables(ctx context.Context, schema string) ([]TableInfo, error) {
	rows, err := b.pool.QueryContext(ctx, `
		SELECT TABLE_SCHEMA, TABLE_NAME, TABLE_TYPE='VIEW'
		FROM information_schema.TABLES
		WHERE TABLE_SCHEMA NOT IN `+mysqlSystemSchemas+`
		  AND (?='' OR TABLE_SCHEMA=?)
		  AND TABLE_TYPE IN ('BASE TABLE','VIEW','SYSTEM VERSIONED')
		ORDER BY TABLE_SCHEMA,TABLE_NAME`, schema, schema)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []TableInfo{}
	for rows.Next() {
		var t TableInfo
		if err := rows.Scan(&t.Schema, &t.Name, &t.IsView); err != nil {
			return nil, err
		}
		result = append(result, t)
	}
	return result, rows.Err()
}

// COLUMN_KEY may report PRI for a UNIQUE NOT NULL column when the table has
// no primary key. Check the declared constraint instead.
func (b *mysqlBackend) DescribeTable(ctx context.Context, schema, table string) ([]ColumnInfo, error) {
	rows, err := b.pool.QueryContext(ctx, `
		SELECT c.COLUMN_NAME, c.COLUMN_TYPE, c.IS_NULLABLE='YES', COALESCE(c.COLUMN_DEFAULT,''),
		       pk.COLUMN_NAME IS NOT NULL
		FROM information_schema.COLUMNS c
		LEFT JOIN information_schema.KEY_COLUMN_USAGE pk
		       ON pk.TABLE_SCHEMA=c.TABLE_SCHEMA AND pk.TABLE_NAME=c.TABLE_NAME
		      AND pk.COLUMN_NAME=c.COLUMN_NAME AND pk.CONSTRAINT_NAME='PRIMARY'
		WHERE c.TABLE_SCHEMA=? AND c.TABLE_NAME=?
		ORDER BY c.ORDINAL_POSITION`, schema, table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []ColumnInfo{}
	for rows.Next() {
		var c ColumnInfo
		if err := rows.Scan(&c.Name, &c.DataType, &c.IsNullable, &c.Default, &c.IsPrimary); err != nil {
			return nil, err
		}
		result = append(result, c)
	}
	return result, rows.Err()
}

func (b *mysqlBackend) ListIndexes(ctx context.Context, schema, table string) ([]IndexInfo, error) {
	// MariaDB does not expose MySQL's EXPRESSION column. Use a capability
	// check so either URL scheme can talk to a compatible server.
	var expressions bool
	err := b.pool.QueryRowContext(ctx, `
		SELECT EXISTS(SELECT 1 FROM information_schema.COLUMNS
			WHERE TABLE_SCHEMA='information_schema' AND TABLE_NAME='STATISTICS'
			  AND COLUMN_NAME='EXPRESSION')`).Scan(&expressions)
	if err != nil {
		return nil, err
	}
	column := "COLUMN_NAME"
	if expressions {
		column = "COALESCE(COLUMN_NAME, EXPRESSION)"
	}
	rows, err := b.pool.QueryContext(ctx, `
		SELECT INDEX_NAME, NON_UNIQUE=0, `+column+`
		FROM information_schema.STATISTICS
		WHERE TABLE_SCHEMA=? AND TABLE_NAME=?
		ORDER BY INDEX_NAME,SEQ_IN_INDEX`, schema, table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []IndexInfo{}
	for rows.Next() {
		var name string
		var unique bool
		var col sql.NullString
		if err := rows.Scan(&name, &unique, &col); err != nil {
			return nil, err
		}
		if len(result) == 0 || result[len(result)-1].Name != name {
			result = append(result, IndexInfo{Name: name, IsUnique: unique, Columns: []string{}})
		}
		if col.Valid {
			index := &result[len(result)-1]
			index.Columns = append(index.Columns, col.String)
		}
	}
	return result, rows.Err()
}

func (b *mysqlBackend) ListForeignKeys(ctx context.Context, schema, table string) ([]ForeignKey, error) {
	rows, err := b.pool.QueryContext(ctx, `
		SELECT CONSTRAINT_NAME,COLUMN_NAME,REFERENCED_TABLE_SCHEMA,REFERENCED_TABLE_NAME,REFERENCED_COLUMN_NAME
		FROM information_schema.KEY_COLUMN_USAGE
		WHERE TABLE_SCHEMA=? AND TABLE_NAME=? AND REFERENCED_TABLE_NAME IS NOT NULL
		ORDER BY CONSTRAINT_NAME,ORDINAL_POSITION`, schema, table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []ForeignKey{}
	for rows.Next() {
		var key ForeignKey
		var col, ref string
		if err := rows.Scan(&key.Name, &col, &key.Schema, &key.Table, &ref); err != nil {
			return nil, err
		}
		if len(result) == 0 || result[len(result)-1].Name != key.Name {
			result = append(result, key)
		}
		k := &result[len(result)-1]
		k.Columns = append(k.Columns, col)
		k.References = append(k.References, ref)
	}
	return result, rows.Err()
}
