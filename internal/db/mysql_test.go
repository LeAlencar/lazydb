package db

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestMySQLConfig(t *testing.T) {
	driver, cfg, err := mysqlConfig("mysql://some%40one:a%3Ab%2Bc%23%3Fd%2F@[::1]/test%20db")
	if err != nil {
		t.Fatal(err)
	}
	if driver != "mysql" || cfg.Addr != "[::1]:3306" || cfg.User != "some@one" || cfg.Passwd != "a:b+c#?d/" || cfg.DBName != "test db" {
		t.Fatal("incorrectly decoded connection")
	}
	if cfg.MultiStatements || cfg.AllowAllFiles || cfg.AllowFallbackToPlaintext || cfg.TLSConfig != "true" {
		t.Error("unsafe defaults")
	}
	driver, cfg, err = mysqlConfig("mariadb://user@localhost:13306/db?tls=false")
	if err != nil || driver != "mariadb" || cfg.Addr != "localhost:13306" || cfg.TLSConfig != "false" {
		t.Error("explicit MariaDB connection settings not preserved")
	}
	for _, dsn := range []string{
		"mysql://user:private@host:invalid/db", "mysql://host/db", "mysql://user:private@host",
		"mysql://user:private@host:0/db", "mysql://user:private@host/db?tls=preferred",
		"mysql://user:private@host/db?tls=skip-verify", "mysql://user:private@host/db?tls=true&tls=false",
		"mysql://user:private@host/db?multiStatements=true", "mysql://user:private@host/db?allowAllFiles=true",
	} {
		_, _, err := mysqlConfig(dsn)
		if err == nil || strings.Contains(err.Error(), "private") {
			t.Error("invalid connection must be rejected without echoing the URL")
		}
	}
}

func TestMySQLReadStatement(t *testing.T) {
	for _, statement := range []string{"SELECT 1", "/* report */ SHOW TABLES", "# header\n-- note\nwith c as (select 1) select * from c", "EXPLAIN SELECT 1"} {
		if !mysqlReadStatement(statement) {
			t.Errorf("unexpectedly rejected %q", statement)
		}
	}
	for _, statement := range []string{"", "/* comment */ CREATE TABLE test (id INT)", "SET @x=1", "CALL write_data()", "SELECT 1 INTO OUTFILE 'a'", "/*! executable comment */ SELECT 1", "/*M! executable comment */ SELECT 1"} {
		if mysqlReadStatement(statement) {
			t.Errorf("unexpectedly accepted %q", statement)
		}
	}
}

func TestMySQLIntegration(t *testing.T) {
	for _, driver := range []string{"mysql", "mariadb"} {
		t.Run(driver, func(t *testing.T) {
			env := "LAZYDB_TEST_" + strings.ToUpper(driver) + "_DSN"
			dsn := os.Getenv(env)
			if dsn == "" {
				t.Skip("set " + env + " to a disposable test database")
			}
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			b, err := Open(ctx, dsn, false)
			if err != nil {
				t.Fatal(err)
			}
			defer b.Close()
			schema := b.DefaultSchema()
			if schema == "" || schema != b.Database() || b.Driver() != driver || b.Host() == "" {
				t.Fatal("incorrect connection metadata")
			}

			base := fmt.Sprintf("lazydb_%d", time.Now().UnixNano())
			parent, child, view := base+"_p`arent", base+"_child", base+"_view"
			exec := func(statement string) {
				t.Helper()
				if _, err := b.ExecuteQuery(ctx, statement); err != nil {
					t.Errorf("%s: %v", statement, err)
				}
			}
			exec("CREATE TABLE " + mysqlQuote(parent) + " (`k``ey` INT NOT NULL, seq INT NOT NULL, amount DECIMAL(24,4), PRIMARY KEY (`k``ey`,seq)) ENGINE=InnoDB")
			defer exec("DROP TABLE " + mysqlQuote(parent))
			exec("CREATE TABLE " + mysqlQuote(child) + " (b INT NOT NULL UNIQUE, a INT, FOREIGN KEY (a,b) REFERENCES " + mysqlQuote(parent) + "(`k``ey`,seq)) ENGINE=InnoDB")
			defer exec("DROP TABLE " + mysqlQuote(child))
			exec("CREATE VIEW " + mysqlQuote(view) + " AS SELECT seq FROM " + mysqlQuote(parent))
			defer exec("DROP VIEW " + mysqlQuote(view))
			exec("INSERT INTO " + mysqlQuote(parent) + " VALUES (2,2,NULL),(1,2,9007199254740993.0100),(1,1,1.0000)")
			for _, list := range []func(context.Context) ([]string, error){b.ListDatabases, b.ListSchemas} {
				names, err := list(ctx)
				if err != nil || !slices.Contains(names, schema) || slices.Contains(names, "information_schema") {
					t.Fatalf("schemas: %v %v", names, err)
				}
			}
			for _, filter := range []string{"", schema} {
				tables, err := b.ListTables(ctx, filter)
				if err != nil || !slices.Contains(tables, TableInfo{Schema: schema, Name: parent}) || !slices.Contains(tables, TableInfo{Schema: schema, Name: view, IsView: true}) {
					t.Fatalf("tables: %v %v", tables, err)
				}
			}
			cols, err := b.DescribeTable(ctx, schema, parent)
			if err != nil || len(cols) != 3 || !cols[0].IsPrimary || !cols[1].IsPrimary || cols[2].IsPrimary || !cols[2].IsNullable {
				t.Fatalf("columns: %v %v", cols, err)
			}
			childCols, err := b.DescribeTable(ctx, schema, child)
			if err != nil || len(childCols) != 2 || childCols[0].IsPrimary {
				t.Fatalf("unique key mistaken for primary key: %v %v", childCols, err)
			}
			idx, err := b.ListIndexes(ctx, schema, parent)
			if err != nil || len(idx) != 1 || !idx[0].IsUnique || !slices.Equal(idx[0].Columns, []string{"k`ey", "seq"}) {
				t.Fatalf("indexes: %v %v", idx, err)
			}
			keys, err := b.ListForeignKeys(ctx, schema, child)
			if err != nil || len(keys) != 1 || !slices.Equal(keys[0].Columns, []string{"a", "b"}) || !slices.Equal(keys[0].References, []string{"k`ey", "seq"}) || keys[0].Table != parent || keys[0].Schema != schema {
				t.Fatalf("foreign keys: %v %v", keys, err)
			}
			if count, err := b.CountRows(ctx, schema, parent); err != nil || count != 3 {
				t.Fatalf("count: %d %v", count, err)
			}
			checkParentPage(t, b, keys[0], []string{"1", "2"})
			preview, err := RelatedRow(ctx, b, keys[0], []string{"1", "2"})
			if err != nil || preview == nil || len(preview.Rows) != 1 || !slices.Equal(preview.Rows[0], []string{"9007199254740993.0100"}) {
				t.Fatalf("related row: %+v %v", preview, err)
			}
			page, err := b.TablePage(ctx, schema, parent, cols, 1, 1)
			if err != nil || len(page.Rows) != 1 || !slices.Equal(page.Rows[0], []string{"1", "2", "9007199254740993.0100"}) || page.Truncated || !page.Numeric[2] {
				t.Fatalf("page: %+v %v", page, err)
			}

			ro, err := Open(ctx, dsn, true)
			if err != nil {
				t.Fatal(err)
			}
			defer ro.Close()
			for _, statement := range []string{"DELETE FROM " + mysqlQuote(parent), "ALTER TABLE " + mysqlQuote(parent) + " ADD COLUMN x INT", "SELECT 1; SELECT 2", "SET @v=1"} {
				if _, err := ro.ExecuteQuery(ctx, statement); err == nil {
					t.Errorf("accepted statement %q", statement)
				}
			}
			result, err := ro.ReadQuery(ctx, "/* comment */\n-- heading\nWITH c AS (SELECT * FROM "+mysqlQuote(parent)+") SELECT NULL, '', 'NULL', '東京', ';' FROM c", 1)
			if err != nil || len(result.Rows) != 1 || !result.Truncated || !result.IsNull(0, 0) || result.IsNull(0, 1) || !slices.Equal(result.Rows[0][1:], []string{"", "NULL", "東京", ";"}) {
				t.Fatalf("query: %+v %v", result, err)
			}
		})
	}
}
