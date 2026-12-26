package db

import (
	"context"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func sqliteFixture(t *testing.T) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "demo #1 %.db")
	if err := os.WriteFile(file, nil, 0600); err != nil {
		t.Fatal(err)
	}
	dsn := "sqlite://" + (&url.URL{Path: filepath.ToSlash(file)}).EscapedPath()
	conn, err := openSQLite(t.Context(), dsn, false)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	for _, stmt := range []string{
		`CREATE TABLE "p""arent" (a INTEGER, b INTEGER, label TEXT, PRIMARY KEY(b,a)) WITHOUT ROWID`,
		`CREATE TABLE child ("id""x" INTEGER PRIMARY KEY, x INTEGER, y INTEGER, note TEXT NOT NULL DEFAULT 'ok', note_size INTEGER AS (length(note)), FOREIGN KEY(y,x) REFERENCES "p""arent")`,
		`CREATE UNIQUE INDEX idx ON child(y,x)`,
		`CREATE INDEX idx_expr ON child(lower(note))`,
		`CREATE VIEW v AS SELECT x, y FROM child`,
		`INSERT INTO "p""arent" VALUES (1,2,'first'),(3,4,'next'),(5,6,'last')`,
		`INSERT INTO child("id""x",x,y) VALUES (3,1,2),(1,5,6),(2,3,4)`,
	} {
		if _, err := conn.ExecuteQuery(t.Context(), stmt); err != nil {
			t.Fatalf("%q: %s", stmt, err)
		}
	}
	return dsn
}

func TestSQLitePaths(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile("hello world.db", nil, 0600); err != nil {
		t.Fatal(err)
	}
	for _, dsn := range []string{"sqlite:hello%20world.db", "sqlite://hello%20world.db"} {
		db, err := Open(t.Context(), dsn, true)
		if err != nil {
			t.Fatalf("%q: %v", dsn, err)
		}
		if db.Database() != "hello world.db" || db.Host() != "local" || db.Driver() != "sqlite" || db.DefaultSchema() != "main" {
			t.Error("wrong database metadata")
		}
		db.Close()
	}
	if err := os.WriteFile("bad.db", []byte("not a database"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, dsn := range []string{"sqlite:", "sqlite:.", "sqlite:bad.db", "sqlite:hello%20world.db?mode=rwc", "sqlite:hello%20world.db?_pragma=query_only(0)", "sqlite:missing.db", "sqlite:invalid%", "sqlite:%00"} {
		for _, ro := range []bool{false, true} {
			db, err := openSQLite(t.Context(), dsn, ro)
			if db != nil {
				db.Close()
				t.Errorf("unexpected handle for %q", dsn)
			}
			if err == nil {
				t.Errorf("unexpectedly opened %q", dsn)
			}
		}
	}
	if _, err := os.Stat("missing.db"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unexpected missing path status %v", err)
	}
}

func TestSQLiteCatalog(t *testing.T) {
	ctx := t.Context()
	db, err := openSQLite(ctx, sqliteFixture(t), true)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if names, err := db.ListDatabases(ctx); err != nil || !slices.Equal(names, []string{"main"}) {
		t.Fatalf("databases %v: %v", names, err)
	}
	if names, err := db.ListSchemas(ctx); err != nil || !slices.Equal(names, []string{"main"}) {
		t.Fatalf("schemas %v: %v", names, err)
	}
	for _, schema := range []string{"", "main"} {
		tables, err := db.ListTables(ctx, schema)
		if err != nil || len(tables) != 3 || tables[1].Name != `p"arent` || !tables[2].IsView {
			t.Fatalf("tables: %+v %v", tables, err)
		}
	}
	if tables, err := db.ListTables(ctx, "missing"); err != nil || len(tables) != 0 {
		t.Fatalf("tables in missing schema: %v %v", tables, err)
	}
	cols, err := db.DescribeTable(ctx, "main", "child")
	if err != nil || len(cols) != 5 || cols[0].IsNullable || !cols[0].IsPrimary || !cols[1].IsNullable || cols[3].Default != "'ok'" || cols[4].Name != "note_size" {
		t.Fatalf("columns: %+v %v", cols, err)
	}
	idx, err := db.ListIndexes(ctx, "main", "child")
	if err != nil || len(idx) != 2 || !idx[0].IsUnique || !slices.Equal(idx[0].Columns, []string{"y", "x"}) || !slices.Equal(idx[1].Columns, []string{"(expression)"}) {
		t.Fatalf("indexes: %+v %v", idx, err)
	}
	fks, err := db.ListForeignKeys(ctx, "main", "child")
	if err != nil || len(fks) != 1 || fks[0].Table != `p"arent` || !slices.Equal(fks[0].Columns, []string{"y", "x"}) || !slices.Equal(fks[0].References, []string{"b", "a"}) {
		t.Fatalf("foreign keys: %+v %v", fks, err)
	}
	if n, err := db.CountRows(ctx, "main", `p"arent`); err != nil || n != 3 {
		t.Fatalf("count %d %v", n, err)
	}
	checkParentPage(t, db, fks[0], []string{"2", "1"})
	preview, err := RelatedRow(ctx, db, fks[0], []string{"2", "1"})
	if err != nil || preview == nil || len(preview.Rows) != 1 || !slices.Equal(preview.Rows[0], []string{"first"}) {
		t.Fatalf("related row: %+v %v", preview, err)
	}
	page, err := db.TablePage(ctx, "main", "child", cols, 1, 1)
	if err != nil || len(page.Rows) != 1 || page.Rows[0][0] != "2" || page.Truncated {
		t.Fatalf("page %+v %v", page, err)
	}
}

func TestSQLiteReadQuery(t *testing.T) {
	ctx := t.Context()
	dsn := sqliteFixture(t)
	for _, ro := range []bool{true, false} {
		db, err := openSQLite(ctx, dsn, ro)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		for _, stmt := range []string{
			"SELECT 1; SELECT 2", "SELECT 1; /* next */ DELETE FROM child",
			"DELETE FROM child", "WITH z AS (SELECT 1) DELETE FROM child",
			"ATTACH DATABASE ':memory:' AS other", "-- hello\nPRAGMA query_only=0",
			"PRAGMA user_version=123", "SELECT 1\x00; DELETE FROM child",
		} {
			if _, err := db.ReadQuery(ctx, stmt, 1); err == nil {
				t.Errorf("allowed read query %q", stmt)
			}
		}
		stmt := `-- leading ;
		/* x */ WITH q AS (SELECT * FROM child)
		SELECT ';it''s fine', 9007199254740993, NULL, '', '東京' FROM q; -- end`
		r, err := db.ReadQuery(ctx, stmt, 2)
		if err != nil || len(r.Rows) != 2 || !r.Truncated || !r.IsNull(0, 2) || r.IsNull(0, 3) || !slices.Equal(r.Rows[0], []string{";it's fine", "9007199254740993", "", "", "東京"}) {
			t.Fatalf("query %+v %v", r, err)
		}
		if n, err := db.CountRows(ctx, "main", "child"); err != nil || n != 3 {
			t.Fatalf("rows after readonly query %d %v", n, err)
		}
		if _, err = db.ExecuteQuery(ctx, "DELETE FROM child; SELECT 1"); err == nil {
			t.Error("editor accepted multiple statements")
		}
		if ro {
			// Check that the underlying handle enforces read-only access even
			// if a statement reaches SQLite without the CLI's syntax check.
			raw := db.(*sqliteBackend).db
			if _, err = raw.ExecContext(ctx, "CREATE TEMP TABLE scratch (id)"); err == nil {
				t.Error("query_only should prohibit temporary writes")
			}
			if _, err = raw.ExecContext(ctx, "ATTACH DATABASE ':memory:' AS other"); err == nil {
				t.Error("connection should refuse additional databases")
			}
			if _, err = db.ExecuteQuery(ctx, "DELETE FROM child"); err == nil {
				t.Error("read-only handle ran write")
			}
		}
		cancelled, cancel := context.WithCancel(ctx)
		cancel()
		if _, err = db.ReadQuery(cancelled, "SELECT 1", 1); !errors.Is(err, context.Canceled) {
			t.Fatalf("expected cancellation, got %v", err)
		}
	}
}

func TestSQLiteStatement(t *testing.T) {
	for _, sql := range []string{"values (1);", "SELECT [a;b], \"x;\" as \"y\", `c;d` FROM e", "/* comment ; */ EXPLAIN SELECT ';';--done"} {
		if err := checkSQLiteStatement(sql, true); err != nil {
			t.Errorf("valid %q: %s", sql, err)
		}
	}
	for _, sql := range []string{" ", ";", "-- none", "SELECT 1; /*", "SELECT 'a", "SELECT [x", "SELECT 1;" + strings.Repeat(" ", 100) + "SELECT 2"} {
		if err := checkSQLiteStatement(sql, true); err == nil {
			t.Errorf("expected invalid %q", sql)
		}
	}
}
