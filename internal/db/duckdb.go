package db

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"math"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/lealencar/lazydb/internal/errcode"
)

const DuckDBSetup = "DuckDB is unavailable in this build. Build with CGO_ENABLED=1 and -tags duckdb on a supported platform (see docs/duckdb.md)."

type duckdbBackend struct {
	db   *sql.DB
	path string
}

func (d *duckdbBackend) Close()                { d.db.Close() }
func (d *duckdbBackend) Driver() string        { return "duckdb" }
func (d *duckdbBackend) Host() string          { return "local" }
func (d *duckdbBackend) Database() string      { return filepath.Base(d.path) }
func (d *duckdbBackend) DefaultSchema() string { return "main" }

func (d *duckdbBackend) CountRows(ctx context.Context, schema, table string) (int, error) {
	var n int
	err := d.db.QueryRowContext(ctx, "SELECT count(*) FROM "+sqliteIdent(schema)+"."+sqliteIdent(table)).Scan(&n)
	return n, err
}

func (d *duckdbBackend) TablePage(ctx context.Context, schema, table string, cols []ColumnInfo, size, page int) (*QueryResult, error) {
	return TableQuery{}.Page(ctx, d, schema, table, cols, size, page)
}

func (d *duckdbBackend) ReadQuery(ctx context.Context, stmt string, limit int) (*QueryResult, error) {
	return d.readQuery(ctx, stmt, readOptions{limit: limit})
}

func (d *duckdbBackend) ExecuteQuery(ctx context.Context, stmt string) (*QueryResult, error) {
	return d.ExecuteBatches(ctx, stmt, nil)
}

func (d *duckdbBackend) ExecuteBatches(ctx context.Context, stmt string, emit func(*QueryResult) error) (*QueryResult, error) {
	return d.readQuery(ctx, stmt, readOptions{limit: interactiveLimit, progress: emit})
}

// The driver materializes a result before Rows.Next. Bound the native result
// itself, retaining one extra row for readOptions.scan. Parentheses preserve
// duplicate column labels, ORDER BY, and any smaller LIMIT in the input.
func (d *duckdbBackend) readQuery(ctx context.Context, stmt string, out readOptions) (*QueryResult, error) {
	if !out.limited() || out.limit < 0 || out.limit == math.MaxInt {
		return nil, errcode.InvalidInput.New("DuckDB requires a bounded query, supply a positive --limit")
	}
	if !utf8.ValidString(stmt) || strings.ContainsRune(stmt, 0) || !duckReadStart.MatchString(stmt) {
		return nil, errcode.InvalidInput.New("DuckDB requires one read-only SELECT, WITH or VALUES statement")
	}
	stmt = strings.TrimSuffix(strings.TrimSpace(stmt), ";")
	query := "(" + stmt + "\n) LIMIT " + strconv.Itoa(out.limit+1)
	if !strings.Contains(stmt, ";") {
		return out.sqlResult(ctx, d.db, false, query)
	}
	conn, err := d.db.Conn(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	// duckdb-go's PrepareContext and QueryContext execute a batch's earlier
	// statements. The driver's plain Prepare rejects a batch without running
	// it. Have DuckDB parse the exact bounded expression on this connection.
	if err := conn.Raw(func(raw any) error {
		prepared, err := raw.(driver.Conn).Prepare(query)
		if err != nil {
			return err
		}
		return prepared.Close()
	}); err != nil {
		return nil, errcode.InvalidInput.Wrap(err)
	}
	return out.sqlResult(ctx, conn, false, query)
}

var duckReadStart = regexp.MustCompile(`(?i)^\s*(select|with|values)\b`)
