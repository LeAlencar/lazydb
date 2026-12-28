package db

import (
	"slices"
	"strings"
	"testing"

	"github.com/lealencar/lazydb/internal/errcode"
)

func TestCockroachConfig(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PGPORT", "5432")
	t.Setenv("PGSSLMODE", "disable")
	cfg, err := cockroachConfig("cockroachdb://reader:p%40ss%23@db.example/orders%20app?options=--cluster%3Dtest-123")
	if err != nil {
		t.Fatal(err)
	}
	c := cfg.ConnConfig
	if c.Host != "db.example" || c.Port != 26257 || c.Database != "orders app" ||
		c.User != "reader" || c.Password != "p@ss#" || c.TLSConfig == nil || c.TLSConfig.InsecureSkipVerify ||
		c.TLSConfig.ServerName != c.Host || len(c.Fallbacks) != 0 || c.RuntimeParams["options"] != "--cluster=test-123" ||
		c.RuntimeParams["default_transaction_read_only"] != "on" {
		t.Fatal("unexpected connection settings")
	}
	cfg, err = cockroachConfig("cockroachdb://root@[::1]:15432/defaultdb?sslmode=disable")
	if err != nil || cfg.ConnConfig.TLSConfig != nil || cfg.ConnConfig.Port != 15432 || cfg.ConnConfig.Host != "::1" {
		t.Fatal("explicit local settings lost")
	}
	for _, target := range []string{"host:bad/db", ":26257/db", "host/", "host/db#fragment", "host/db?host=other",
		"host/db?sslmode=require&sslmode=disable", "host/db?sslmode=bad", "host/db?sslmode=verify-full&sslrootcert=%00"} {
		_, err := Open(t.Context(), "cockroachdb://user:never_print@"+target, true)
		if err == nil || errcode.Classify(err, errcode.Failed) != errcode.InvalidProfile || strings.Contains(err.Error(), "never_print") {
			t.Fatal("expected a redacted connection string error")
		}
	}
}

func TestCockroachReadOnly(t *testing.T) {
	b := &cockroachBackend{} // Reject unsupported operations before touching the wire.
	for _, sql := range []string{"SET TRANSACTION READ WRITE", "BEGIN", "UPDATE t SET a = 1", "EXPLAIN SELECT 1", "SELECT 1\x00"} {
		if _, err := b.ExecuteQuery(t.Context(), sql); err == nil {
			t.Fatal("accepted a non-query in the editor")
		}
		if _, err := b.ReadQuery(t.Context(), sql, 1); err == nil {
			t.Fatal("accepted a non-query")
		}
		if _, err := StreamRead(t.Context(), b, sql, 1, func(*QueryResult) error { return nil }); err == nil {
			t.Fatal("accepted a non-query in a report")
		}
	}
	if err := EditCell(t.Context(), b, "public", "items", nil, 0, 0, nil); err == nil {
		t.Fatal("cell editing should be unavailable")
	}
	if _, err := parsePageSelect(b.Driver(), "public", "SELECT * FROM t ORDER BY id"); err == nil {
		t.Fatal("accepted ambiguous search path")
	}
	q, err := parsePageSelect(b.Driver(), "public", `SELECT * FROM PUBLIC."t""X" ORDER BY ID`)
	if err != nil || q.schema != "public" || q.table != `t"X` || !slices.Equal(q.order, []string{"id"}) {
		t.Fatalf("wrong identifier folding: %+v %v", q, err)
	}
}
