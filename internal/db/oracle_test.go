package db

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	go_ora "github.com/sijms/go-ora/v2"
	"github.com/sijms/go-ora/v2/network"
)

func TestOracleURL(t *testing.T) {
	for _, tc := range []struct {
		dsn, host string
		port      int
	}{
		{"oracle://app%40example:p%40ss%2B%23%2F%3F@db:1522/svc.local", "db", 1522},
		{"oracle://app%40example:p%40ss%2B%23%2F%3F@[::1]/svc.local", "::1", 1521},
	} {
		u, err := oracleURL(tc.dsn)
		if err != nil {
			t.Fatal(err)
		}
		cfg, err := go_ora.ParseConfig(u.String())
		if err != nil || cfg.UserID != "app@example" || cfg.Password != "p@ss+#/?" ||
			cfg.ServiceName != "svc.local" || len(cfg.Servers) != 1 ||
			cfg.Servers[0].Addr != tc.host || cfg.Servers[0].Port != tc.port {
			t.Error("Oracle driver did not receive the expected URL components")
		}
	}
	for _, dsn := range []string{
		"mysql://user:private@host/db", "oracle://user:private@host:bad/db",
		"oracle://user:private@host:0/db", "oracle://user:private@host:65536/db",
		"oracle://user:private@/db", "oracle://:private@host/db", "oracle://user@host/db",
		"oracle://user:private@host", "oracle://user:private@host/svc%2Fextra",
		"oracle://user:private@host/db#extra", "oracle://user:private@host/db?trace+file=output",
		"oracle://user:private@host/%GG", "oracle://user:private@host/svc%29",
	} {
		if _, err := oracleURL(dsn); err == nil || strings.Contains(err.Error(), "private") {
			t.Error("invalid connection must be rejected without echoing credentials")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Open(ctx, "oracle://user:private@host:1521/db", true); !errors.Is(err, context.Canceled) {
		t.Error("expected a canceled connection")
	}
}

func TestOracleIdentifiers(t *testing.T) {
	if got := oracleTable(`a"b`, `Odd.Name`); got != `"a""b"."Odd.Name"` {
		t.Fatalf("quoted table = %s", got)
	}
}

func TestOracleStatement(t *testing.T) {
	for _, query := range []string{
		"select 1 from dual",
		`SELECT ';', 'it''s; here', "UPDATE" FROM "Odd;Name"`,
		`SELECT q'[it's; here]', nq'<;>', q'!;!', q'§x;y§' FROM dual`,
		"SELECT /* ; */ 1 -- ;\n FROM dual",
	} {
		got, verb, err := oracleStatement(" -- header\n /* SQL */ "+query+"; /* end */ -- ;", true)
		if err != nil || got != query || verb != "SELECT" {
			t.Errorf("SELECT: got %q, %q, %v", got, verb, err)
		}
	}
	for _, query := range []string{
		"", "-- no statement", "SELECTED", "SELECT_1", "; SELECT 1 FROM dual",
		"SELECT 1 FROM dual; -- next\nSELECT 2 FROM dual", "SELECT 1 FROM dual;;",
		"/* initial comment */ DELETE FROM t", "CREATE TABLE t (i NUMBER)", "ALTER SESSION SET X=Y",
		"WITH x AS (SELECT * FROM t) SELECT * FROM x", "BEGIN NULL; END;", "COMMIT",
		"SELECT * FROM t FOR /*comment*/ UPDATE", "SELECT s.nextval FROM dual", "SELECT a INTO b FROM t",
		"SELECT '\x00' FROM dual", "SELECT 'unclosed", "SELECT q'[unclosed'", "SELECT /* unclosed",
	} {
		if _, _, err := oracleStatement(query, true); err == nil {
			t.Errorf("CLI accepted %q", query)
		}
	}
	for _, tc := range []struct{ sql, want, verb string }{
		{"update t set x=';'; -- end", "update t set x=';'", "UPDATE"},
		{"BEGIN NULL; END;", "BEGIN NULL; END;", "BEGIN"},
		{"WITH t AS (SELECT 1 FROM dual) SELECT * FROM t;", "WITH t AS (SELECT 1 FROM dual) SELECT * FROM t", "WITH"},
	} {
		got, verb, err := oracleStatement(tc.sql, false)
		if err != nil || got != tc.want || verb != tc.verb {
			t.Errorf("interactive: got %q, %q, %v", got, verb, err)
		}
	}
	b := &oracleBackend{readOnly: true}
	if _, err := b.ExecuteQuery(t.Context(), "DELETE FROM t"); !errors.Is(err, errOracleSelect) {
		t.Error("read-only connection must check interactive statements too")
	}
	b.schema = "SYS"
	if _, err := b.ReadQuery(t.Context(), "SELECT 1 FROM dual", 1); err == nil {
		t.Error("SYS cannot enforce read-only transactions")
	}
}

func TestOracleIntegration(t *testing.T) {
	dsn := os.Getenv("LAZYDB_TEST_ORACLE_DSN")
	if dsn == "" {
		t.Skip("set LAZYDB_TEST_ORACLE_DSN to an isolated Oracle 12c+ test database")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	b, err := Open(ctx, dsn, false)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	schema := b.DefaultSchema()
	if b.Driver() != "oracle" || b.Host() == "" || b.Database() == "" || schema == "" {
		t.Fatal("missing Oracle connection metadata")
	}
	if names, err := b.ListDatabases(ctx); err != nil || !slices.Contains(names, b.Database()) {
		t.Fatalf("databases: %v %v", names, err)
	}
	if names, err := b.ListSchemas(ctx); err != nil || !slices.Contains(names, schema) {
		t.Fatalf("schemas: %v %v", names, err)
	}

	// Stay within the 30-byte identifier limit on 12.1. Register cleanup only
	// after each successful CREATE and give it a fresh timeout on test failure.
	base := fmt.Sprintf("lazydb_%x", time.Now().UnixNano())
	parent, child := base+" P", base+" C"
	p, c := oracleTable(schema, parent), oracleTable(schema, child)
	exec := func(statement string) {
		t.Helper()
		if result, err := b.ExecuteQuery(ctx, statement); err != nil || result.Command == "" {
			t.Fatalf("%s: %+v %v", statement, result, err)
		}
	}
	drop := func(name string) {
		cleanup, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, err := b.ExecuteQuery(cleanup, "DROP TABLE "+name+" PURGE"); err != nil {
			t.Errorf("drop %s: %v", name, err)
		}
	}
	exec("CREATE TABLE " + p + ` ("Key A" NUMBER, "Seq" NUMBER, amount NUMBER(24,4) DEFAULT 42, PRIMARY KEY ("Key A", "Seq"))`)
	defer drop(p)
	exec("CREATE TABLE " + c + ` (b NUMBER, a NUMBER, payload LONG RAW, FOREIGN KEY (a, b) REFERENCES ` + p + ` ("Key A", "Seq"))`)
	defer drop(c)
	exec("INSERT INTO " + p + " VALUES (2, 1, NULL)")
	exec("INSERT INTO " + p + " VALUES (1, 2, 9007199254740993.01);")
	exec("INSERT INTO " + p + " VALUES (1, 1, 0)")
	exec("INSERT INTO " + c + " VALUES (2, 1, HEXTORAW('4142'))")

	for _, filter := range []string{"", schema} {
		tables, err := b.ListTables(ctx, filter)
		if err != nil || !slices.Contains(tables, TableInfo{Schema: schema, Name: parent}) {
			t.Fatalf("missing test table: %v", err)
		}
	}
	// Use an existing dictionary view so the test account needs no CREATE VIEW privilege.
	views, err := b.ListTables(ctx, "SYS")
	if err != nil || !slices.Contains(views, TableInfo{Schema: "SYS", Name: "ALL_TAB_COLUMNS", IsView: true}) {
		t.Fatalf("missing dictionary view: %v", err)
	}
	cols, err := b.DescribeTable(ctx, schema, parent)
	if err != nil || len(cols) != 3 || !cols[0].IsPrimary || !cols[1].IsPrimary ||
		cols[0].IsNullable || cols[2].IsPrimary || !cols[2].IsNullable || cols[2].Default != "42" || cols[2].DataType != "NUMBER(24,4)" {
		t.Fatalf("columns: %+v %v", cols, err)
	}
	pk := []string{"Key A", "Seq"}
	indexes, err := b.ListIndexes(ctx, schema, parent)
	if err != nil || len(indexes) != 1 || !indexes[0].IsUnique || !slices.Equal(indexes[0].Columns, pk) {
		t.Fatalf("indexes: %+v %v", indexes, err)
	}
	keys, err := b.ListForeignKeys(ctx, schema, child)
	if err != nil || len(keys) != 1 || !slices.Equal(keys[0].Columns, []string{"A", "B"}) ||
		keys[0].Schema != schema || keys[0].Table != parent || !slices.Equal(keys[0].References, pk) {
		t.Fatalf("foreign keys: %+v %v", keys, err)
	}
	if n, err := b.CountRows(ctx, schema, parent); err != nil || n != 3 {
		t.Fatalf("count: %d %v", n, err)
	}
	preview, err := RelatedRow(ctx, b, keys[0], []string{"1", "2"})
	if err != nil || preview == nil || len(preview.Rows) != 1 || !slices.Equal(preview.Rows[0], []string{"9007199254740993.01"}) {
		t.Fatalf("related row: %+v %v", preview, err)
	}
	page, err := b.TablePage(ctx, schema, parent, cols, 1, 1)
	if err != nil || len(page.Rows) != 1 || page.Truncated || !page.Numeric[2] ||
		!slices.Equal(page.Rows[0], []string{"1", "2", "9007199254740993.01"}) {
		t.Fatalf("page: %+v %v", page, err)
	}
	if page, err := b.TablePage(ctx, schema, child, nil, 1, 0); err != nil || len(page.Rows) != 1 ||
		!slices.Equal(page.Rows[0], []string{"2", "1", "0x4142"}) {
		t.Fatalf("page without primary key: %+v %v", page, err)
	}
	reader, err := Open(ctx, dsn, true)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	for _, statement := range []string{"DELETE FROM " + c, "SELECT * FROM " + p + " FOR UPDATE", "SELECT 1 FROM dual; SELECT 2 FROM dual"} {
		if _, err := reader.ExecuteQuery(ctx, statement); err == nil {
			t.Errorf("read-only connection accepted %q", statement)
		}
	}
	const decimal = "12345678901234567890.123456789012345678"
	r, err := reader.ReadQuery(ctx, "SELECT CAST("+decimal+" AS NUMBER(38,18)), TO_BLOB(HEXTORAW('4142')) FROM SYS.DUAL", 1)
	if err != nil || len(r.Rows) != 1 || !r.Numeric[0] || !slices.Equal(r.Rows[0], []string{decimal, "0x4142"}) {
		t.Fatalf("decimal and BLOB: %+v %v", r, err)
	}

	// A read-only snapshot may briefly predate the fixture DDL (ORA-01466).
	// Retry only these test reads, each in a new transaction.
	deadline := time.Now().Add(3 * time.Second)
	read := func(statement string) (*QueryResult, error) {
		for {
			r, err := reader.ReadQuery(ctx, statement, 1)
			var ora *network.OracleError
			if !errors.As(err, &ora) || ora.ErrCode != 1466 || time.Now().After(deadline) {
				return r, err
			}
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(100 * time.Millisecond):
			}
		}
	}
	r, err = read("SELECT NULL, 'NULL', HEXTORAW('4142'), ';' FROM " + p + ";")
	if err != nil || len(r.Rows) != 1 || !r.Truncated || !r.IsNull(0, 0) || r.IsNull(0, 1) ||
		!slices.Equal(r.Rows[0], []string{"", "NULL", "0x4142", ";"}) {
		t.Fatalf("query: %+v %v", r, err)
	}
	if r, err := read("SELECT * FROM " + c + " WHERE 1=0"); err != nil || len(r.Rows) != 0 || len(r.Columns) != 3 {
		t.Fatalf("empty result after truncation: %+v %v", r, err)
	}
	// Query pages use read-only transactions too. Check them once those
	// snapshots can see both fixture tables.
	checkParentPage(t, b, keys[0], []string{"1", "2"})
}

// A delayed Oracle break must not reach the next read on this backend.
// A single pool slot makes physical session reuse observable without sleeps.
func TestOracleStreamSessionIntegration(t *testing.T) {
	dsn := os.Getenv("LAZYDB_TEST_ORACLE_DSN")
	if dsn == "" {
		t.Skip("set LAZYDB_TEST_ORACLE_DSN to an isolated Oracle test database")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	b, err := openOracle(ctx, dsn, true, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	b.(*oracleBackend).pool.SetMaxOpenConns(1)
	session := func() string {
		t.Helper()
		r, err := b.ReadQuery(ctx, "SELECT SYS_CONTEXT('USERENV', 'SESSIONID') FROM SYS.DUAL", 1)
		if err != nil || len(r.Rows) != 1 || r.Rows[0][0] == "" {
			t.Fatalf("session read failed: %v", err)
		}
		return r.Rows[0][0]
	}
	before := session()
	if session() != before {
		t.Fatal("a complete read did not reuse the healthy session")
	}
	const stmt = "SELECT LEVEL FROM SYS.DUAL CONNECT BY LEVEL <= 729"
	request, stop := context.WithCancel(ctx)
	defer stop()
	_, err = StreamRead(request, b, stmt, 0, func(*QueryResult) error {
		stop()
		return nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled stream: %v", err)
	}
	after := session()
	if after == before {
		t.Fatal("cancelled stream returned its session to the pool")
	}
	truncated, err := StreamRead(ctx, b, stmt, 1, func(*QueryResult) error { return nil })
	if err != nil || !truncated {
		t.Fatalf("expected limited stream: truncated=%v err=%v", truncated, err)
	}
	if session() == after {
		t.Fatal("truncated stream returned its interrupted session to the pool")
	}
}
