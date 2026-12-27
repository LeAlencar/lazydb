package db

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

func editPage(t *testing.T, b Backend, table string) *QueryResult {
	t.Helper()
	ctx, schema := t.Context(), b.DefaultSchema()
	cols, err := b.DescribeTable(ctx, schema, table)
	if err != nil {
		t.Fatal(err)
	}
	page, err := b.TablePage(ctx, schema, table, cols, 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	return page
}

func TestEditCellSQLite(t *testing.T) {
	testEditCell(t, sqliteFixture(t))
}

func TestEditCellIntegration(t *testing.T) {
	for _, driver := range []string{"postgres", "mysql", "mariadb", "sqlserver", "oracle"} {
		t.Run(driver, func(t *testing.T) {
			env := "LAZYDB_TEST_" + strings.ToUpper(driver) + "_DSN"
			if driver == "postgres" {
				env = "LAZYDB_TEST_DSN"
			}
			dsn := os.Getenv(env)
			if dsn == "" {
				t.Skip("set " + env + " to an isolated test database")
			}
			testEditCell(t, dsn)
		})
	}
}

func testEditCell(t *testing.T, dsn string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	b, err := Open(ctx, dsn, false)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	schema, table := b.DefaultSchema(), fmt.Sprintf("edit %x", time.Now().UnixNano())
	d, err := browserFor(b)
	if err != nil {
		t.Fatal(err)
	}
	textType, generated, suffix := "varchar(100)", "int GENERATED ALWAYS AS (amount + 1) STORED", ""
	column := `n"ote`
	switch b.Driver() {
	case "sqlite":
		textType = "text COLLATE NOCASE"
	case "mysql", "mariadb":
		column, suffix = "n\x60ote", " ENGINE=InnoDB"
	case "sqlserver":
		column, textType, generated = "n]ote", "nvarchar(100)", "AS (amount + 1)"
	case "oracle":
		column, textType, generated = "Note Text", "varchar2(100)", "GENERATED ALWAYS AS (amount + 1) VIRTUAL"
	}
	target := d.quote(schema) + "." + d.quote(table)
	exec := func(stmt string) {
		t.Helper()
		if _, err := b.ExecuteQuery(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
	exec("CREATE TABLE " + target + " (tenant int NOT NULL, seq int NOT NULL, " + d.quote(column) + " " + textType +
		", amount int NOT NULL, derived " + generated + ", PRIMARY KEY(seq,tenant))" + suffix)
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		drop := "DROP TABLE " + target
		if d.driver == "oracle" {
			drop += " PURGE"
		}
		if _, err := b.ExecuteQuery(cleanup, drop); err != nil {
			t.Error(err)
		}
	}()
	for _, pair := range []string{"1,1", "1,2", "2,2"} {
		exec("INSERT INTO " + target + " (tenant, seq, " + d.quote(column) + ", amount) VALUES (" + pair + ", 'same', 4)")
	}
	page := editPage(t, b, table)
	ro, err := Open(ctx, dsn, true)
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	text := "O'Brien ? ' ; --"
	if err := EditCell(ctx, ro, schema, table, page, 1, 2, &text); !errors.Is(err, errEditReadOnly) {
		t.Fatalf("read-only edit: %v", err)
	}
	for _, col := range []int{0, 1, 4} {
		if err := EditCell(ctx, b, schema, table, page, 1, col, new("7")); err == nil {
			t.Fatalf("allowed edit to key or generated column %d", col)
		}
	}
	edit, err := EditCellReturning(ctx, b, schema, table, page, 1, 2, &text)
	if err != nil {
		t.Fatal(err)
	}
	if page.Rows[1][2] != "same" {
		t.Fatal("edit mutated the cached page")
	}
	if err := EditCell(ctx, b, schema, table, page, 1, 2, nil); !errors.Is(err, errEditConflict) {
		t.Fatalf("stale edit: %v", err)
	}
	page = editPage(t, b, table)
	if len(page.Rows) != 3 || page.Rows[0][2] != "same" || page.Rows[1][2] != text || page.Rows[2][2] != "same" {
		t.Fatalf("wrong row changed: %+v", page)
	}
	columns, err := b.DescribeTable(ctx, schema, table)
	if err != nil {
		t.Fatal(err)
	}
	if row, col, ok := edit.Locate(page, columns); !ok || row != 1 || col != 2 {
		t.Fatal("could not identify the committed cell on the new page")
	}
	for _, next := range []*string{nil, new("NULL"), new("")} {
		err := EditCell(ctx, b, schema, table, page, 1, 2, next)
		if d.driver == "oracle" && next != nil && *next == "" {
			if err == nil {
				t.Fatal("Oracle empty string was silently converted to NULL")
			}
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		page = editPage(t, b, table)
		if page.IsNull(1, 2) != (next == nil) || next != nil && page.Rows[1][2] != *next {
			t.Fatalf("NULL or literal changed: %+v", page)
		}
	}
	if err := EditCell(ctx, b, schema, table, page, 1, 3, new("-15")); err != nil {
		t.Fatal(err)
	}
	page = editPage(t, b, table)
	if page.Rows[1][3] != "-15" || page.Rows[1][4] != "-14" {
		t.Fatalf("numeric edit: %+v", page)
	}
	exec("UPDATE " + target + " SET " + d.quote(column) + " = 'SAME' WHERE tenant = 1 AND seq = 1")
	if err := EditCell(ctx, b, schema, table, page, 0, 2, &text); !errors.Is(err, errEditConflict) {
		t.Fatalf("case-only change: %v", err)
	}
	exec("DELETE FROM " + target + " WHERE tenant = 1 AND seq = 2")
	if err := EditCell(ctx, b, schema, table, page, 1, 2, &text); !errors.Is(err, errEditConflict) {
		t.Fatalf("deleted row: %v", err)
	}
}

func TestEditCellSQLiteRejectsUnsafeTargets(t *testing.T) {
	ctx := t.Context()
	b, err := Open(ctx, sqliteFixture(t), false)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	for _, stmt := range []string{
		"CREATE TABLE nokey(id INTEGER NOT NULL UNIQUE, note TEXT)",
		"INSERT INTO nokey VALUES(1, 'original')",
		"CREATE TABLE nullable(id TEXT PRIMARY KEY, note TEXT)",
		"INSERT INTO nullable VALUES(NULL, 'original')",
		"CREATE TABLE invalid(id BLOB PRIMARY KEY, note TEXT)",
		"INSERT INTO invalid VALUES(X'4142', 'original')",
		"CREATE TABLE dynamic(id INT PRIMARY KEY, note TEXT)",
		"INSERT INTO dynamic VALUES(1.5, 'original')",
		"CREATE TABLE binarydata(id INTEGER PRIMARY KEY, payload BLOB, note TEXT)",
		"INSERT INTO binarydata VALUES(1, X'4142', X'4142')",
	} {
		if _, err := b.ExecuteQuery(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		table string
		col   int
	}{
		{"v", 1}, {"nokey", 1}, {"nullable", 1}, {"invalid", 1}, {"dynamic", 1},
		{"binarydata", 1}, {"binarydata", 2}, {"child", 4},
	} {
		page := editPage(t, b, tc.table)
		if err := EditCell(ctx, b, "main", tc.table, page, 0, tc.col, new("9")); err == nil {
			t.Errorf("accepted %s column %d", tc.table, tc.col)
		}
	}
	page := editPage(t, b, "child")
	for _, tc := range []struct {
		row  *QueryResult
		i, j int
		val  *string
	}{
		{nil, 0, 0, nil}, {page, -1, 3, new("n")}, {page, 0, -1, new("n")},
		{page, len(page.Rows), 3, new("n")}, {page, 0, len(page.Columns), new("n")},
		{page, 0, 3, nil}, {page, 0, 1, new("not a number")},
		{&QueryResult{Columns: page.Columns, Rows: page.Rows}, 0, 3, new("n")},
	} {
		if err := EditCell(ctx, b, "main", "child", tc.row, tc.i, tc.j, tc.val); err == nil {
			t.Errorf("accepted invalid edit at %d, %d", tc.i, tc.j)
		}
	}
	if _, err := b.ExecuteQuery(ctx, "ALTER TABLE child RENAME COLUMN note TO memo"); err != nil {
		t.Fatal(err)
	}
	if err := EditCell(ctx, b, "main", "child", page, 0, 3, new("n")); err == nil {
		t.Fatal("stale column name was allowed")
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if err := EditCell(cancelled, b, "main", "child", page, 0, 3, new("n")); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled edit: %v", err)
	}
}

func TestEditCellSQLiteRollback(t *testing.T) {
	ctx := t.Context()
	b, err := Open(ctx, sqliteFixture(t), false)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	raw := b.(*sqliteBackend).db
	_, err = raw.ExecContext(ctx, `
		CREATE TABLE vals (
			id INTEGER PRIMARY KEY,
			note TEXT UNIQUE ON CONFLICT REPLACE,
			fk INTEGER REFERENCES child("id""x") DEFERRABLE INITIALLY DEFERRED
		);
		INSERT INTO vals VALUES (1, 'old', 1), (2, 'taken', 2);
		CREATE TRIGGER skip_edit BEFORE UPDATE OF note ON vals WHEN NEW.note='skip'
		BEGIN
			DELETE FROM vals WHERE id=2;
			SELECT RAISE(IGNORE);
		END;
		CREATE TRIGGER rewrite AFTER UPDATE OF note ON vals WHEN NEW.note='rewrite'
		BEGIN
			UPDATE vals SET note='other' WHERE id=NEW.id;
		END;`)
	if err != nil {
		t.Fatal(err)
	}
	page := editPage(t, b, "vals")
	for _, tc := range []struct {
		col   int
		value string
	}{
		{1, "taken"}, {1, "skip"}, {1, "rewrite"}, {2, "999"},
	} {
		if edit, err := EditCellReturning(ctx, b, "main", "vals", page, 0, tc.col, &tc.value); err == nil || edit != nil {
			t.Errorf("expected rollback for %q", tc.value)
		}
		r := editPage(t, b, "vals")
		if len(r.Rows) != 2 || r.Rows[0][1] != "old" || r.Rows[1][1] != "taken" || r.Rows[0][2] != "1" {
			t.Fatalf("edit %q left changes: %+v", tc.value, r)
		}
	}
	if err := EditCell(ctx, b, "main", "vals", page, 0, 1, new("saved")); err != nil {
		t.Fatalf("could not start the next edit: %v", err)
	}
}

// SQLite stores distinct TEXT and BLOB keys that can render identically.
// Editing the BLOB row by its displayed value would modify the TEXT row.
func TestEditCellSQLiteBinaryAliases(t *testing.T) {
	ctx := t.Context()
	b, err := Open(ctx, sqliteFixture(t), false)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	for _, stmt := range []string{
		"CREATE TABLE mixed(id TEXT PRIMARY KEY, note TEXT)",
		"INSERT INTO mixed VALUES ('A','same'), (x'41','same'), ('0xff','same'), (x'ff','same')",
	} {
		if _, err := b.ExecuteQuery(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
	page := editPage(t, b, "mixed")
	for _, i := range []int{2, 3} {
		if !page.IsBinary(i, 0) {
			t.Fatal("missing binary key metadata")
		}
		if err := EditCell(ctx, b, "main", "mixed", page, i, 1, new("changed")); err == nil {
			t.Fatal("rebound binary key as text")
		}
	}
	for _, row := range editPage(t, b, "mixed").Rows {
		if row[1] != "same" {
			t.Fatal("text row was modified")
		}
	}
}
