//go:build cockroachdb

package db

import (
	"context"
	"errors"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func TestCockroachIntegration(t *testing.T) {
	dsn := os.Getenv("LAZYDB_TEST_COCKROACHDB_DSN")
	if dsn == "" {
		t.Skip("set LAZYDB_TEST_COCKROACHDB_DSN to a disposable loopback CockroachDB")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	cfg, err := cockroachConfig(dsn)
	if err != nil || !slices.Contains([]string{"localhost", "127.0.0.1", "::1"}, cfg.ConnConfig.Host) {
		t.Fatal("expected a local CockroachDB test URL")
	}
	// Keep setup and teardown on an independent, writable fixture connection.
	// Exercise the same account through lazydb to test read-only enforcement.
	delete(cfg.ConnConfig.RuntimeParams, "default_transaction_read_only")
	owner, err := pgx.ConnectConfig(ctx, cfg.ConnConfig)
	if err != nil {
		t.Fatal("cannot open fixture connection")
	}
	defer owner.Close(context.Background())
	if _, err := owner.Exec(ctx, "SHOW crdb_version"); err != nil {
		t.Fatal("expected CockroachDB")
	}
	schema := fmt.Sprintf(`Test"Schema%d`, time.Now().UnixNano())
	s := pgx.Identifier{schema}.Sanitize()
	if _, err := owner.Exec(ctx, "CREATE SCHEMA "+s); err != nil {
		t.Fatal(err)
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, err := owner.Exec(cleanup, "DROP SCHEMA "+s+" CASCADE"); err != nil {
			t.Error(err)
		}
	}()
	const name = `Odd"Parent`
	parent := pgx.Identifier{schema, name}.Sanitize()
	for _, stmt := range []string{
		`CREATE TABLE ` + parent + ` ("id""x" INT8, seq INT8, label STRING DEFAULT 'hello', PRIMARY KEY (seq, "id""x"))`,
		`CREATE TABLE ` + s + `.child (b INT8, a INT8, v STRING, INDEX by_v (v) STORING (a),
			CONSTRAINT composite_fk FOREIGN KEY (a,b) REFERENCES ` + parent + ` (seq, "id""x"))`,
		`CREATE VIEW ` + s + `.labels AS SELECT label FROM ` + parent,
		`INSERT INTO ` + parent + ` VALUES (1,2,'first'), (1,3,NULL), (2,4,'last')`,
		`INSERT INTO ` + s + `.child VALUES (1,2,'child')`,
	} {
		if _, err := owner.Exec(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
	b, err := Open(ctx, dsn, false)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if b.Driver() != "cockroachdb" || b.DefaultSchema() != "public" || b.Database() != cfg.ConnConfig.Database {
		t.Fatal("wrong engine or database")
	}
	t.Run("catalog", func(t *testing.T) {
		databases, err := b.ListDatabases(ctx)
		if err != nil || !slices.Contains(databases, b.Database()) {
			t.Fatalf("databases: %v", err)
		}
		schemas, err := b.ListSchemas(ctx)
		if err != nil || !slices.Contains(schemas, schema) || slices.Contains(schemas, "crdb_internal") {
			t.Fatalf("schemas: %v", err)
		}
		tables, err := b.ListTables(ctx, schema)
		if err != nil || len(tables) != 3 || !slices.Contains(tables, TableInfo{schema, name, false}) ||
			!slices.Contains(tables, TableInfo{schema, "labels", true}) {
			t.Fatalf("tables: %+v %v", tables, err)
		}
		idx, err := b.ListIndexes(ctx, schema, name)
		if err != nil || len(idx) != 1 || !idx[0].IsUnique || !slices.Equal(idx[0].Columns, []string{"seq", `id"x`}) {
			t.Fatalf("primary index: %+v %v", idx, err)
		}
		idx, err = b.ListIndexes(ctx, schema, "child")
		if err != nil || !reflect.DeepEqual(idx, []IndexInfo{{Name: "by_v", Columns: []string{"v"}}}) {
			t.Fatalf("secondary index: %+v %v", idx, err)
		}
	})
	t.Run("keys", func(t *testing.T) {
		keys, err := b.ListForeignKeys(ctx, schema, "child")
		want := ForeignKey{Name: "composite_fk", Columns: []string{"a", "b"}, Schema: schema, Table: name, References: []string{"seq", `id"x`}}
		if err != nil || !reflect.DeepEqual(keys, []ForeignKey{want}) {
			t.Fatalf("foreign keys: %+v %v", keys, err)
		}
		incoming, err := Incoming(ctx, b, schema, name)
		reverse := ForeignKey{Name: want.Name, Columns: want.References, Schema: schema, Table: "child", References: want.Columns}
		if err != nil || !reflect.DeepEqual(incoming, []ForeignKey{reverse}) {
			t.Fatalf("incoming keys: %+v %v", incoming, err)
		}
		row, err := RelatedRow(ctx, b, want, []string{"2", "1"})
		if err != nil || row == nil || !reflect.DeepEqual(row.Rows, [][]string{{"first"}}) {
			t.Fatalf("parent preview: %+v %v", row, err)
		}
	})
	t.Run("pages", func(t *testing.T) {
		cols, err := b.DescribeTable(ctx, schema, name)
		if err != nil || len(cols) != 3 || cols[0].Name != `id"x` || !cols[0].IsPrimary || !cols[1].IsPrimary ||
			cols[2].IsPrimary || !cols[2].IsNullable || cols[2].DataType != "STRING" || !strings.Contains(cols[2].Default, "hello") {
			t.Fatalf("columns: %+v %v", cols, err)
		}
		page, err := b.TablePage(ctx, schema, name, cols, 1, 1)
		if err != nil || len(page.Rows) != 1 || !page.IsNull(0, 2) || page.Rows[0][1] != "3" {
			t.Fatalf("offset page: %+v %v", page, err)
		}
		checkKeysetPages(t, b, schema, name, cols)
		checkQueryPages(t, b, schema, name, cols)
		cols, err = b.DescribeTable(ctx, schema, "child")
		if err != nil || len(cols) != 3 || slices.ContainsFunc(cols, func(c ColumnInfo) bool { return c.IsPrimary }) {
			t.Fatalf("implicit rowid: %+v %v", cols, err)
		}
		if _, _, err := testPager(t, b, nil).Read(ctx, "SELECT * FROM "+s+".child ORDER BY a", 1, ""); !errors.Is(err, ErrPageOrder) {
			t.Fatalf("accepted missing primary key: %v", err)
		}
	})
	t.Run("queries", func(t *testing.T) {
		for _, sql := range []string{"WITH t AS (SELECT 1) DELETE FROM " + parent, "SELECT 1; SELECT 2"} {
			if _, err := b.ExecuteQuery(ctx, sql); err == nil {
				t.Fatal("expected the server to reject a write or multiple statements")
			}
		}
		if n, err := b.CountRows(ctx, schema, name); err != nil || n != 3 {
			t.Fatalf("row count: %d %v", n, err)
		}
		r, err := b.ReadQuery(ctx, "SELECT NULL, '', 'NULL', i FROM generate_series(1, 3) AS g(i)", 2)
		if err != nil || !r.Truncated || len(r.Rows) != 2 || !r.IsNull(0, 0) || r.IsNull(0, 1) || r.Rows[0][2] != "NULL" || !r.Numeric[3] {
			t.Fatalf("bounded query: %+v %v", r, err)
		}
		child, stop := context.WithCancel(ctx)
		defer stop()
		_, err = b.ExecuteBatches(child, "SELECT * FROM generate_series(1, 5000)", func(*QueryResult) error {
			stop()
			return nil
		})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancel: %v", err)
		}
		r, err = b.ExecuteQuery(ctx, "SELECT current_setting('transaction_read_only')")
		if err != nil || !reflect.DeepEqual(r.Rows, [][]string{{"on"}}) {
			t.Fatalf("read-only editor after cancel: %+v %v", r, err)
		}
	})
}
