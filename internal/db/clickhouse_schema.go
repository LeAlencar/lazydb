package db

import (
	"context"
	"errors"
	"strconv"
	"strings"
)

var ErrClickHousePaging = errors.New("ClickHouse keys allow duplicates. Run query without token paging")

// Databases correspond to browser schemas. Use the server's catalog
// visibility rules and keep internal databases out of the sidebar.
const clickHouseSystem = "('system', 'information_schema', 'INFORMATION_SCHEMA')"

func (b *clickHouseBackend) ListDatabases(ctx context.Context) ([]string, error) {
	return b.ListSchemas(ctx)
}

func (b *clickHouseBackend) ListSchemas(ctx context.Context) ([]string, error) {
	return clickHouseCatalog(ctx, b, "SELECT name FROM system.databases WHERE name NOT IN "+clickHouseSystem+" ORDER BY name",
		1, func(row []string) string { return row[0] })
}

func (b *clickHouseBackend) ListTables(ctx context.Context, schema string) ([]TableInfo, error) {
	return clickHouseCatalog(ctx, b, `
		SELECT database, name, engine FROM system.tables
		WHERE database NOT IN `+clickHouseSystem+` AND is_temporary = 0
		  AND ({p1:String} = '' OR database = {p1:String})
		ORDER BY database, name`, 3, func(row []string) TableInfo {
		return TableInfo{Schema: row[0], Name: row[1], IsView: strings.HasSuffix(row[2], "View")}
	}, schema)
}

func (b *clickHouseBackend) DescribeTable(ctx context.Context, schema, table string) ([]ColumnInfo, error) {
	// A MergeTree primary key is a sparse index, not a unique row identity.
	// Do not opt into row edits, keyset navigation or continuation tokens.
	return clickHouseCatalog(ctx, b, `
		SELECT name, type, default_expression FROM system.columns
		WHERE database = {p1:String} AND table = {p2:String}
		ORDER BY position`, 3, func(row []string) ColumnInfo {
		typ := strings.TrimPrefix(row[1], "LowCardinality(")
		return ColumnInfo{Name: row[0], DataType: row[1], Default: row[2], IsNullable: strings.HasPrefix(typ, "Nullable(")}
	}, schema, table)
}

func clickHouseCatalog[T any](ctx context.Context, b *clickHouseBackend, statement string, width int, convert func([]string) T, args ...any) ([]T, error) {
	items := []T{}
	_, err := StreamRead(ctx, b, statement, 0, func(r *QueryResult) error {
		if len(r.Columns) != width {
			return errors.New("unexpected ClickHouse catalog columns")
		}
		for _, row := range r.Rows {
			items = append(items, convert(row))
		}
		return nil
	}, args...)
	if err != nil {
		return nil, err
	}
	return items, nil
}

func (b *clickHouseBackend) ListIndexes(ctx context.Context, schema, table string) ([]IndexInfo, error) {
	return []IndexInfo{}, ctx.Err()
}

func (b *clickHouseBackend) ListForeignKeys(ctx context.Context, schema, table string) ([]ForeignKey, error) {
	return []ForeignKey{}, ctx.Err()
}

func (b *clickHouseBackend) Incoming(ctx context.Context, schema, table string) ([]ForeignKey, error) {
	return []ForeignKey{}, ctx.Err()
}

func (b *clickHouseBackend) CountRows(ctx context.Context, schema, table string) (int, error) {
	r, err := b.ReadQuery(ctx, "SELECT count() FROM "+clickHouseQuote(schema)+"."+clickHouseQuote(table), 1)
	if err != nil {
		return 0, err
	}
	if len(r.Rows) == 1 && len(r.Columns) == 1 && !r.Truncated {
		if n, err := strconv.Atoi(r.Rows[0][0]); err == nil && n >= 0 {
			return n, nil
		}
	}
	return 0, errors.New("invalid ClickHouse row count")
}

func (b *clickHouseBackend) TablePage(ctx context.Context, schema, table string, columns []ColumnInfo, size, page int) (*QueryResult, error) {
	return TableQuery{}.Page(ctx, b, schema, table, columns, size, page)
}
