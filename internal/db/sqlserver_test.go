package db

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/microsoft/go-mssqldb/msdsn"
)

func TestSQLServerConfig(t *testing.T) {
	cfg, err := sqlServerConfig("sqlserver://a%40b:s%3A%23%40%2F@[::1]:1433/name%20with%20spaces")
	if err != nil || cfg.User != "a@b" || cfg.Password != "s:#@/" || cfg.Database != "name with spaces" || cfg.Host != "::1" || cfg.Port != 1433 || cfg.Instance != "" || cfg.Encryption != msdsn.EncryptionRequired || cfg.TLSConfig.InsecureSkipVerify {
		t.Fatalf("incorrect SQL Server URL handling: %v", err)
	}
	cfg, err = sqlServerConfig("sqlserver://test@localhost?database=demo&TrustServerCertificate=true")
	if err != nil || cfg.Database != "demo" || !cfg.TLSConfig.InsecureSkipVerify {
		t.Fatalf("explicit server settings: %v", err)
	}
	for _, dsn := range []string{
		"sqlserver://example:private@host:0/db",
		"sqlserver://example:private@host:bad/db",
		"sqlserver://user:private@host/db?database=other",
		"sqlserver://user:private@host/db?change+password=private",
		"sqlserver://user:private@host/db?encrypt=false&Encrypt=true",
		"sqlserver://user:private@host/db?bad=%2",
	} {
		if _, err := sqlServerConfig(dsn); err == nil || strings.Contains(err.Error(), "private") {
			t.Fatal("invalid DSN should be rejected without disclosing credentials")
		}
	}
}

func TestSQLServerSelect(t *testing.T) {
	for _, src := range []string{
		"", "/*x*/", "SELECT 1; SELECT 2", "SELECT 1 UPDATE t SET col=0", "DELETE FROM t", "EXEC p",
		"SELECT 1 INTO t", "SELECT (1))", "SELECT 1) AS t;", "SELECT 'partial", "SELECT x AS [unclosed",
		"SELECT (", "SELECT 1 /*", "SELECT 1; /* xx */ DELETE FROM t", "SELECT NEXT /*x*/ VALUE FOR seq",
		"SELECT * FROM OPENQUERY(r,'select 1')", "SELECT * FROM OPENROWSET(a,b,c)",
	} {
		if _, err := sqlServerStatement(src, true); err == nil {
			t.Errorf("accepted %q", src)
		}
	}
	for src, want := range map[string]string{
		"SELECT 'it''s; one', [x]]y], \"x\"\"y\";":                         "SELECT 'it''s; one', [x]]y], \"x\"\"y\"",
		"/* a /* b */ c */ SELECT 1; -- d":                                 "SELECT 1",
		"SELECT * FROM demo ORDER BY i;":                                   "SELECT * FROM demo ORDER BY i OFFSET 0 ROWS",
		"SELECT TOP (3) * FROM demo ORDER BY i":                            "SELECT TOP (3) * FROM demo ORDER BY i",
		"SELECT 1, row_number() OVER (ORDER BY i) FROM demo":               "SELECT 1, row_number() OVER (ORDER BY i) FROM demo",
		"SELECT i FROM demo ORDER BY i OFFSET 1 ROW FETCH NEXT 1 ROW ONLY": "SELECT i FROM demo ORDER BY i OFFSET 1 ROW FETCH NEXT 1 ROW ONLY",
	} {
		got, err := sqlServerStatement(src, true)
		if err != nil || got != want {
			t.Errorf("%q: got %q (%v), want %q", src, got, err, want)
		}
	}
}

func TestSQLServerInteractiveStatement(t *testing.T) {
	stmt := "INSERT INTO [x] VALUES (';'); -- one statement"
	if got, err := sqlServerStatement(stmt, false); err != nil || got != stmt {
		t.Fatalf("unexpected statement %q %v", got, err)
	}
	if _, err := sqlServerStatement("SELECT 1; DELETE FROM [x]", false); err == nil {
		t.Fatal("accepted two commands")
	}
}

func TestSQLServerIntegration(t *testing.T) {
	dsn := os.Getenv("LAZYDB_TEST_SQLSERVER_DSN")
	if dsn == "" {
		t.Skip("set LAZYDB_TEST_SQLSERVER_DSN to a disposable test database")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	b, err := openSQLServer(ctx, dsn, false)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	schema := b.DefaultSchema()
	if b.Driver() != "sqlserver" || b.Host() == "" || b.Database() == "" || schema == "" {
		t.Fatal("incomplete database metadata")
	}

	base := fmt.Sprintf("lazydb_%d", time.Now().UnixNano())
	parent, child, view := base+"_p]arent", base+"_child", base+"_view"
	p, c, v := sqlServerTable(schema, parent), sqlServerTable(schema, child), sqlServerTable(schema, view)
	create := func(kind, qualified, definition string) {
		t.Helper()
		if _, err := b.ExecuteQuery(ctx, "CREATE "+kind+" "+qualified+" "+definition); err != nil {
			t.Fatal(err)
		}
	}
	drop := func(kind, qualified string) {
		t.Helper()
		if _, err := b.ExecuteQuery(ctx, "DROP "+kind+" "+qualified); err != nil {
			t.Error(err)
		}
	}
	create("TABLE", p, "([k]]ey] int NOT NULL, seq int NOT NULL, amount decimal(24,4) DEFAULT 1, PRIMARY KEY ([k]]ey], seq))")
	defer drop("TABLE", p)
	create("TABLE", c, "(b int NOT NULL, a int, FOREIGN KEY (a,b) REFERENCES "+p+" ([k]]ey],seq))")
	defer drop("TABLE", c)
	create("VIEW", v, "AS SELECT seq FROM "+p)
	defer drop("VIEW", v)
	if _, err := b.ExecuteQuery(ctx, "INSERT INTO "+p+" VALUES (2,2,NULL),(1,2,9007199254740993.0100),(1,1,1.0000)"); err != nil {
		t.Fatal(err)
	}
	if names, err := b.ListDatabases(ctx); err != nil || !slices.Contains(names, b.Database()) {
		t.Fatalf("databases: %v %v", names, err)
	}
	if names, err := b.ListSchemas(ctx); err != nil || !slices.Contains(names, schema) || slices.Contains(names, "sys") || slices.Contains(names, "db_owner") {
		t.Fatalf("schemas: %v %v", names, err)
	}
	for _, filter := range []string{schema, ""} {
		tables, err := b.ListTables(ctx, filter)
		if err != nil || !slices.Contains(tables, TableInfo{Schema: schema, Name: parent}) || !slices.Contains(tables, TableInfo{Schema: schema, Name: view, IsView: true}) {
			t.Fatalf("tables: %v %v", tables, err)
		}
	}
	cols, err := b.DescribeTable(ctx, schema, parent)
	if err != nil || len(cols) != 3 || !cols[0].IsPrimary || !cols[1].IsPrimary || cols[2].IsPrimary || cols[2].DataType != "decimal(24,4)" || !cols[2].IsNullable || cols[2].Default == "" {
		t.Fatalf("columns: %+v %v", cols, err)
	}
	idx, err := b.ListIndexes(ctx, schema, parent)
	if err != nil || len(idx) != 1 || !idx[0].IsUnique || !slices.Equal(idx[0].Columns, []string{"k]ey", "seq"}) {
		t.Fatalf("indexes: %+v %v", idx, err)
	}
	keys, err := b.ListForeignKeys(ctx, schema, child)
	if err != nil || len(keys) != 1 || keys[0].Table != parent || !slices.Equal(keys[0].Columns, []string{"a", "b"}) || !slices.Equal(keys[0].References, []string{"k]ey", "seq"}) {
		t.Fatalf("keys: %+v %v", keys, err)
	}
	checkParentPage(t, b, keys[0], []string{"1", "2"})
	preview, err := RelatedRow(ctx, b, keys[0], []string{"1", "2"})
	if err != nil || preview == nil || len(preview.Rows) != 1 || !slices.Equal(preview.Rows[0], []string{"9007199254740993.0100"}) {
		t.Fatalf("related row: %+v %v", preview, err)
	}
	page, err := b.TablePage(ctx, schema, parent, cols, 1, 1)
	if err != nil || len(page.Rows) != 1 || !slices.Equal(page.Rows[0], []string{"1", "2", "9007199254740993.0100"}) || !page.Numeric[2] {
		t.Fatalf("page: %+v %v", page, err)
	}
	ro, err := openSQLServer(ctx, dsn, true)
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	for _, stmt := range []string{"DELETE FROM " + p, "SELECT 1; SELECT 2", "SELECT 1 SELECT 2", "SELECT 1 INTO #temp", "SELECT 1 DELETE FROM " + p} {
		if _, err := ro.ExecuteQuery(ctx, stmt); err == nil {
			t.Errorf("accepted statement %s", stmt)
		}
	}
	if n, err := ro.CountRows(ctx, schema, parent); err != nil || n != 3 {
		t.Fatalf("count: %d %v", n, err)
	}
	r, err := ro.ReadQuery(ctx, "SELECT seq AS a, amount AS a, NULL, N'東京' FROM "+p+" ORDER BY amount DESC;", 2)
	if err != nil || len(r.Rows) != 2 || !r.Truncated || !r.IsNull(0, 2) || !slices.Equal(r.Columns, []string{"a", "a", "", ""}) || !slices.Equal(r.Rows[0], []string{"2", "9007199254740993.0100", "", "東京"}) {
		t.Fatalf("query: %+v %v", r, err)
	}
	const id = "8fe317a0-3c8f-4955-af31-a515b72b6560"
	r, err = ro.ReadQuery(ctx, "SELECT CAST('"+id+"' AS uniqueidentifier), CAST(0x4142 AS binary(2))", 1)
	if err != nil || len(r.Rows) != 1 || !slices.Equal(r.Rows[0], []string{id, "0x4142"}) {
		t.Fatalf("typed values: %+v %v", r, err)
	}
	r, err = ro.ReadQuery(ctx, "SELECT 1 WHERE 0=1", 2)
	if err != nil || len(r.Rows) != 0 || r.Truncated || len(r.Columns) != 1 {
		t.Fatalf("empty: %+v %v", r, err)
	}
}
