package db

import (
	"context"
	"errors"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestReadQuery(t *testing.T) {
	dsn := os.Getenv("LAZYDB_TEST_DSN")
	if dsn == "" {
		t.Skip("set LAZYDB_TEST_DSN to run PostgreSQL tests")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	pool, err := Open(ctx, dsn, true)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	for _, tc := range []struct{ sql, code string }{
		{"CREATE TABLE lazydb_read_only_probe (i int)", "25006"},
		{"SELECT 1; SELECT 2", "42601"},
		{"SELECT 1/0", "22012"},
	} {
		_, err := pool.ReadQuery(ctx, tc.sql, 5)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != tc.code {
			t.Errorf("%s: got %v, want SQLSTATE %s", tc.sql, err, tc.code)
		}
	}
	r, err := pool.ReadQuery(ctx, "SELECT generate_series(1, 10000000)", 2)
	if err != nil || !r.Truncated || len(r.Rows) != 2 {
		t.Fatalf("truncation: %+v %v", r, err)
	}

	r, err = pool.ReadQuery(ctx, "SELECT NULL, 'NULL', '', 9007199254740993.0100, '東京', true, ARRAY[1,2]", 1)
	if err != nil {
		t.Fatal(err)
	}
	if r.Truncated || !r.IsNull(0, 0) || r.IsNull(0, 1) || r.IsNull(0, 2) || !r.Numeric[3] {
		t.Fatalf("metadata: %+v", r)
	}
	for i, want := range []string{"", "NULL", "", "9007199254740993.0100", "東京", "t", "{1,2}"} {
		if r.Rows[0][i] != want {
			t.Errorf("field %d = %q, want %q", i, r.Rows[0][i], want)
		}
	}
	r, err = pool.ReadQuery(ctx, "SELECT 1 AS id WHERE false", 1)
	if err != nil || len(r.Rows) != 0 || len(r.Columns) != 1 {
		t.Fatalf("empty: %+v %v", r, err)
	}

	// Only read catalog objects that already exist, even on a shared test DB.
	if _, err := pool.ListDatabases(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.ListSchemas(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.ListTables(ctx, ""); err != nil {
		t.Fatal(err)
	}
	if cols, err := pool.DescribeTable(ctx, "pg_catalog", "pg_class"); err != nil || len(cols) == 0 {
		t.Fatalf("columns: %v, %v", cols, err)
	}
	if idx, err := pool.ListIndexes(ctx, "pg_catalog", "pg_class"); err != nil || len(idx) == 0 {
		t.Fatalf("indexes: %v, %v", idx, err)
	}
	if _, err := pool.ListForeignKeys(ctx, "pg_catalog", "pg_class"); err != nil {
		t.Fatal(err)
	}
}

func TestCatalogAndPaging(t *testing.T) {
	dsn := os.Getenv("LAZYDB_TEST_DSN")
	if dsn == "" {
		t.Skip("set LAZYDB_TEST_DSN to run PostgreSQL tests")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal("invalid test DSN")
	}
	// Keep these temporary objects on a single session. Closing it removes them.
	cfg.MaxConns = 1
	pg, err := pgxpool.NewWithConfig(ctx, cfg)
	pool := &postgresBackend{Pool: pg}
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	_, err = pool.Exec(ctx, `
		CREATE TEMP TABLE "Odd""Parent" ("id""x" int, seq int, label text, PRIMARY KEY ("id""x",seq));
		CREATE TEMP TABLE child (b int, a int, FOREIGN KEY (a,b) REFERENCES "Odd""Parent");
		INSERT INTO "Odd""Parent" VALUES (2,4,'last'),(1,3,'next'),(1,2,'first')`)
	if err != nil {
		t.Fatal(err)
	}
	var schema string
	if err := pool.QueryRow(ctx, "SELECT nspname FROM pg_namespace WHERE oid=pg_my_temp_schema()").Scan(&schema); err != nil {
		t.Fatal(err)
	}
	const name = `Odd"Parent`
	expected := []string{`id"x`, "seq"}
	cols, err := pool.DescribeTable(ctx, schema, name)
	if err != nil || len(cols) != 3 || !cols[0].IsPrimary || !cols[1].IsPrimary {
		t.Fatalf("columns: %+v %v", cols, err)
	}
	idx, err := pool.ListIndexes(ctx, schema, name)
	if err != nil || len(idx) != 1 || !slices.Equal(idx[0].Columns, expected) {
		t.Fatalf("indexes: %+v %v", idx, err)
	}
	fks, err := pool.ListForeignKeys(ctx, schema, "child")
	if err != nil || len(fks) != 1 || !slices.Equal(fks[0].Columns, []string{"a", "b"}) || !slices.Equal(fks[0].References, expected) {
		t.Fatalf("keys: %+v %v", fks, err)
	}
	if n, err := pool.CountRows(ctx, schema, name); err != nil || n != 3 {
		t.Fatalf("count %d %v", n, err)
	}
	checkParentPage(t, pool, fks[0], []string{"1", "2"})
	preview, err := RelatedRow(ctx, pool, fks[0], []string{"1", "2"})
	if err != nil || preview == nil || len(preview.Rows) != 1 || !slices.Equal(preview.Rows[0], []string{"first"}) {
		t.Fatalf("related row: %+v %v", preview, err)
	}
	page, err := pool.TablePage(ctx, schema, name, cols, 1, 1)
	if err != nil || len(page.Rows) != 1 || !slices.Equal(page.Rows[0], []string{"1", "3", "next"}) {
		t.Fatalf("page: %+v %v", page, err)
	}
}
