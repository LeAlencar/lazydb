//go:build duckdb && cgo && (((linux || darwin) && (amd64 || arm64)) || (windows && amd64))

package db

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lealencar/lazydb/internal/db/duckdbtest"
	"github.com/lealencar/lazydb/internal/sshtunnel"
)

func duckFile(t *testing.T, readOnly bool) (Backend, string) {
	t.Helper()
	dsn, path := duckdbtest.File(t)
	b, err := Open(t.Context(), dsn, readOnly)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(b.Close)
	return b, path
}

func TestDuckDBFileOnly(t *testing.T) {
	ctx := t.Context()
	dsn, path := duckdbtest.File(t)
	t.Chdir(filepath.Dir(path))
	if err := os.WriteFile("bad", []byte("not a database"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{
		"duckdb:", "duckdb::memory:", "duckdb:.", "duckdb:bad", "duckdb:missing", "duckdb:%00",
		"duckdb://remote/private", "duckdb:https://remote/private", "duckdb:%2F%2Fserver/file", "duckdb:md:test",
		dsn + "?access_mode=read_write", dsn + "#private", dsn + "%3Fenable_external_access=true", dsn + "%23private",
	} {
		if b, err := Open(ctx, target, false); b != nil || err == nil || strings.Contains(err.Error(), "private") {
			t.Fatalf("invalid target %q: %v", target, err)
		}
	}
	if _, err := os.Stat("missing"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("created a missing DuckDB file")
	}
	if _, err := OpenWithSSH(ctx, dsn, true, &sshtunnel.Config{}); err == nil || !strings.Contains(err.Error(), "network database") {
		t.Fatal("DuckDB accepted SSH")
	}
	b, err := Open(ctx, "DuCkDb:./test%20data.duckdb", true)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if b.Driver() != "duckdb" || b.Database() != filepath.Base(path) || b.Host() != "local" || b.DefaultSchema() != "main" {
		t.Fatal("unexpected connection metadata")
	}
	// A second tab can reuse the already locked database instance.
	other, err := Open(ctx, dsn, false)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if n, err := other.CountRows(ctx, "main", "items"); err != nil || n != 3 {
		t.Fatalf("second tab count %d: %v", n, err)
	}
}

func TestDuckDBCatalogAndBrowser(t *testing.T) {
	ctx := t.Context()
	b, _ := duckFile(t, false)
	if names, err := b.ListDatabases(ctx); err != nil || !slices.Equal(names, []string{"test data"}) {
		t.Fatalf("databases %v: %v", names, err)
	}
	const schema, table = "Sales Data", `p"arent`
	if names, err := b.ListSchemas(ctx); err != nil || !slices.Equal(names, []string{schema, "main"}) {
		t.Fatalf("schemas %v: %v", names, err)
	}
	if tables, err := b.ListTables(ctx, ""); err != nil || len(tables) != 4 || tables[1].Name != table || !tables[2].IsView {
		t.Fatalf("tables %+v: %v", tables, err)
	}
	if tables, err := b.ListTables(ctx, schema); err != nil || len(tables) != 2 {
		t.Fatalf("tables %+v: %v", tables, err)
	}
	if cols, err := b.DescribeTable(ctx, "main", "items"); err != nil || len(cols) != 3 ||
		!cols[0].IsPrimary || cols[0].IsNullable || !cols[1].IsNullable || cols[1].Default != "'new'" || cols[2].DataType != "DECIMAL(20,3)" {
		t.Fatalf("columns %+v: %v", cols, err)
	}
	if idx, err := b.ListIndexes(ctx, schema, "child"); err != nil || len(idx) != 1 || !idx[0].IsUnique || !slices.Equal(idx[0].Columns, []string{"y", "x"}) {
		t.Fatalf("indexes %+v: %v", idx, err)
	}
	keys, err := b.ListForeignKeys(ctx, schema, "child")
	if err != nil || len(keys) != 1 || keys[0].Table != table ||
		!slices.Equal(keys[0].Columns, []string{"y", "x"}) || !slices.Equal(keys[0].References, []string{"A,B", `id"x`}) {
		t.Fatalf("foreign keys %+v: %v", keys, err)
	}
	if incoming, err := Incoming(ctx, b, schema, table); err != nil || len(incoming) != 1 || incoming[0].Table != "child" ||
		!slices.Equal(incoming[0].Columns, keys[0].References) || !slices.Equal(incoming[0].References, keys[0].Columns) {
		t.Fatalf("incoming %+v: %v", incoming, err)
	}
	if count, err := b.CountRows(ctx, schema, table); err != nil || count != 3 {
		t.Fatalf("count %d: %v", count, err)
	}
	cols, err := b.DescribeTable(ctx, schema, table)
	if err != nil || len(cols) != 3 {
		t.Fatalf("columns %+v: %v", cols, err)
	}
	checkQueryPages(t, b, schema, table, cols)
	page, err := b.TablePage(ctx, schema, table, cols, 1, 1)
	if err != nil || len(page.Rows) != 1 || page.Rows[0][2] != "middle" {
		t.Fatalf("page %+v: %v", page, err)
	}
	q := TableQuery{Filters: []Filter{{Column: "A,B", Value: "2"}}, Sort: `id"x`, Desc: true}
	first, err := q.BrowsePage(ctx, b, schema, table, cols, 1, 0, PageCursor{})
	if err != nil || !first.Truncated || first.Rows[0][2] != "middle" {
		t.Fatalf("first %+v: %v", first, err)
	}
	last, err := q.BrowsePage(ctx, b, schema, table, cols, 1, 1, q.Cursor(cols, first, false))
	if err != nil || last.Truncated || len(last.Rows) != 1 || last.Rows[0][2] != "first" {
		t.Fatalf("last %+v: %v", last, err)
	}
	if err := EditCell(ctx, b, schema, table, last, 0, 2, new("changed")); err == nil {
		t.Fatal("enabled cell edits")
	}
}

func TestDuckDBReadBoundsAndTypes(t *testing.T) {
	ctx := t.Context()
	b, _ := duckFile(t, true)
	r, err := b.ReadQuery(ctx, `WITH data AS (SELECT * FROM items) SELECT id,label,amount FROM data ORDER BY id;`, 3)
	if err != nil || r.Truncated || len(r.Rows) != 3 || !r.Numeric[2] || r.Rows[0][2] != "12345678901234567.891" ||
		!r.IsNull(0, 1) || r.IsNull(1, 1) || r.Rows[1][1] != "" || r.IsNull(2, 1) || r.Rows[2][1] != "NULL" {
		t.Fatalf("values %+v: %v", r, err)
	}
	r, err = b.ReadQuery(ctx, `SELECT 'a;b' AS n, 18446744073709551615::UBIGINT AS n,
		from_hex('00FF') AS payload, '01234567-89ab-cdef-0123-456789abcdef'::UUID AS id`, 1)
	if err != nil || !slices.Equal(r.Columns, []string{"n", "n", "payload", "id"}) || !r.Numeric[1] || !r.IsBinary(0, 2) ||
		!slices.Equal(r.Rows[0], []string{"a;b", "18446744073709551615", "0x00ff", "01234567-89ab-cdef-0123-456789abcdef"}) {
		t.Fatalf("types %+v: %v", r, err)
	}
	r, err = b.ReadQuery(ctx, `SELECT * FROM range(100000000000) LIMIT 2`, 1)
	if err != nil || !r.Truncated || len(r.Rows) != 1 {
		t.Fatalf("limit %+v: %v", r, err)
	}
	r, err = b.ReadQuery(ctx, `SELECT * FROM range(10) LIMIT 1`, 2)
	if err != nil || r.Truncated || len(r.Rows) != 1 {
		t.Fatalf("inner limit %+v: %v", r, err)
	}
	r, err = b.ExecuteQuery(ctx, `SELECT * FROM range(100000000000)`)
	if err != nil || !r.Truncated || len(r.Rows) != interactiveLimit {
		t.Fatalf("interactive limit: %v", err)
	}
	n := 0
	consume := func(batch *QueryResult) error { n += len(batch.Rows); return nil }
	more, err := StreamRead(ctx, b, "SELECT * FROM items WHERE id > ?", 1, consume, 0)
	if err != nil || !more || n != 1 {
		t.Fatalf("stream %d: %v", n, err)
	}
	if _, err := StreamRead(ctx, b, "SELECT 1", 0, consume); err == nil || n != 1 {
		t.Fatal("unbounded stream")
	}
}

func TestDuckDBRestrictedSessions(t *testing.T) {
	ctx := t.Context()
	for _, ro := range []bool{false, true} {
		b, path := duckFile(t, ro)
		t.Chdir(filepath.Dir(path))
		before, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile("other.csv", []byte("id\n42\n"), 0600); err != nil {
			t.Fatal(err)
		}
		r, err := b.ReadQuery(ctx, `SELECT current_setting('access_mode'), current_setting('enable_external_access'),
			current_setting('autoinstall_known_extensions'), current_setting('autoload_known_extensions'),
			current_setting('allow_persistent_secrets'), current_setting('lock_configuration')`, 1)
		if err != nil || !slices.Equal(r.Rows[0], []string{"read_only", "false", "false", "false", "false", "true"}) {
			t.Fatalf("settings %+v: %v", r, err)
		}
		for _, stmt := range []string{
			"DELETE FROM items", "WITH x AS (SELECT 1) DELETE FROM items", "CREATE TEMP TABLE t AS SELECT 1",
			"ATTACH 'other.duckdb'", "INSTALL httpfs", "LOAD httpfs", "SET enable_external_access = true",
			"COPY items TO 'export.csv'", "SELECT 1; SELECT 2", "SELECT 1); CREATE TEMP TABLE t AS SELECT 1; (SELECT 2", "SELECT 1\x00; SELECT 2",
			"SELECT * FROM read_blob('test data.duckdb')",
			"SELECT * FROM read_csv('other.csv')", "SELECT * FROM read_text('other.csv')", "SELECT * FROM glob('*.csv')", "SELECT * FROM 'other.csv'",
		} {
			if _, err := b.ReadQuery(ctx, stmt, 1); err == nil {
				t.Errorf("ReadQuery accepted %q", stmt)
			}
			if _, err := b.ExecuteQuery(ctx, stmt); err == nil {
				t.Errorf("editor accepted %q", stmt)
			}
		}
		if _, err := b.ReadQuery(ctx, "SELECT * FROM t", 1); err == nil {
			t.Fatal("batch had side effects")
		}
		b.Close()
		after, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(before, after) {
			t.Fatal("database changed")
		}
		for _, file := range []string{"other.duckdb", "export.csv", path + ".tmp"} {
			if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("created %s", file)
			}
		}
	}
}

func TestDuckDBCancellation(t *testing.T) {
	b, _ := duckFile(t, true)
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := b.ReadQuery(ctx, "SELECT sum(sqrt(i)) FROM range(100000000000) t(i)", 1)
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > 5*time.Second {
		t.Fatalf("interrupt: %v", err)
	}
	if r, err := b.ReadQuery(t.Context(), "VALUES (1)", 1); err != nil || len(r.Rows) != 1 {
		t.Fatalf("reuse %+v: %v", r, err)
	}
}
