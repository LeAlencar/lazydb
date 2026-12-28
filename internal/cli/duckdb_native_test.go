//go:build duckdb && cgo && (((linux || darwin) && (amd64 || arm64)) || (windows && amd64))

package cli

import (
	"strings"
	"testing"

	"github.com/lealencar/lazydb/internal/db/duckdbtest"
)

func TestDuckDBCLI(t *testing.T) {
	isolatedCLI(t)
	dsn, _ := duckdbtest.File(t)
	checkPing(t, "duckdb", "--dsn", dsn)
	run(t, "", 0, "doctor", "--ping", "--dsn", dsn, "--json")
	t.Setenv("DUCKDB_TEST_URL", dsn)
	run(t, "", 0, "connections", "add", "reader", "--env", "DUCKDB_TEST_URL", "--json")
	checkPing(t, "duckdb", "--conn", "reader")
	out, _ := run(t, "", 0, "describe", "items", "--conn", "reader", "--json")
	if !strings.Contains(out, `"primary_key":true`) || !strings.Contains(out, "DECIMAL(20,3)") {
		t.Fatal(out)
	}
	out, _ = run(t, "SELECT id, label FROM items ORDER BY id", 0, "query", "--dsn", dsn, "--limit", "1", "--json")
	if !strings.Contains(out, `"rows":[["1",null]]`) || !strings.Contains(out, `"truncated":true`) {
		t.Fatal(out)
	}
	_, msg := run(t, "DELETE FROM items", 1, "query", "--dsn", dsn, "--json")
	checkErrorCode(t, msg, "invalid_input", "correct_input")
	checkReport(t, "SELECT 42 AS sample_id, NULL AS memo FROM range(2)", "--dsn", dsn, "--limit", "3")
}
