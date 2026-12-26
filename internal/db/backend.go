package db

import "context"

// Backend is the common contract for the interactive browser and the CLI.
type Backend interface {
	Close()
	Driver() string
	Database() string
	Host() string
	DefaultSchema() string
	ListDatabases(ctx context.Context) ([]string, error)
	ListSchemas(ctx context.Context) ([]string, error)
	ListTables(ctx context.Context, schema string) ([]TableInfo, error)
	DescribeTable(ctx context.Context, schema, table string) ([]ColumnInfo, error)
	ListIndexes(ctx context.Context, schema, table string) ([]IndexInfo, error)
	ListForeignKeys(ctx context.Context, schema, table string) ([]ForeignKey, error)
	CountRows(ctx context.Context, schema, table string) (int, error)
	TablePage(ctx context.Context, schema, table string, columns []ColumnInfo, size, page int) (*QueryResult, error)
	ReadQuery(ctx context.Context, sql string, limit int) (*QueryResult, error)
	ExecuteQuery(ctx context.Context, sql string) (*QueryResult, error)
}
