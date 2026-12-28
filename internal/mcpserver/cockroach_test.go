//go:build cockroachdb

package mcpserver

import (
	"os"
	"testing"
	"time"

	"github.com/lealencar/lazydb/internal/db"
)

func TestCockroachTools(t *testing.T) {
	dsn := os.Getenv("LAZYDB_TEST_COCKROACHDB_DSN")
	if dsn == "" {
		t.Skip("set LAZYDB_TEST_COCKROACHDB_DSN to a disposable loopback CockroachDB")
	}
	pool, err := db.Open(t.Context(), dsn, true)
	if err != nil {
		t.Fatal("cannot connect to test CockroachDB")
	}
	t.Cleanup(pool.Close)
	s, _ := connect(t, pool, 5*time.Second)
	if got := call(t, s, "ping", args{}, false); got != `{"driver":"cockroachdb","schema":"public"}` {
		t.Fatalf("ping: %s", got)
	}
	got := call(t, s, "query", args{"sql": "SELECT NULL AS x, '' AS y FROM generate_series(1, 2)", "limit": 1}, false)
	if got != `{"columns":["x","y"],"row_count":1,"rows":[[null,""]],"truncated":true}` {
		t.Fatalf("query: %s", got)
	}
	for _, sql := range []string{"SELECT 1; SELECT 2", "SELECT repeat('x', 1048577)", "SET TRANSACTION READ WRITE"} {
		call(t, s, "query", args{"sql": sql}, true)
	}
}
