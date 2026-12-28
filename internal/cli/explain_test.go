package cli

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
)

func TestExplainDiscovery(t *testing.T) {
	out, _ := run(t, "", 0, "--help")
	if !strings.Contains(out, "explain [SQL]") {
		t.Fatal("missing explain command")
	}
	out, _ = run(t, "", 0, "--help", "--json")
	var guide struct {
		Explain struct {
			Drivers, Result []string
			ReadOnly        bool `json:"read_only"`
			Analyze         *bool
		}
	}
	if err := json.Unmarshal([]byte(out), &guide); err != nil || !guide.Explain.ReadOnly ||
		guide.Explain.Analyze == nil || *guide.Explain.Analyze ||
		!slices.Equal(guide.Explain.Drivers, []string{"sqlite", "postgres"}) ||
		!slices.Equal(guide.Explain.Result, []string{"driver", "plan", "truncated"}) {
		t.Fatalf("unexpected explain guide: %+v, %v", guide.Explain, err)
	}
}

func TestExplainRefusals(t *testing.T) {
	isolatedCLI(t)
	for _, sql := range []string{
		"UPDATE orders SET total = 0", "SELECT 1; SELECT 2",
		"WITH x AS (SELECT 1) DELETE FROM orders", "SELECT * INTO copy FROM orders",
		"ANALYZE orders", "EXPLAIN ANALYZE SELECT 1", "EXPLAIN (ANALYZE TRUE) SELECT 1",
		"SELECT * FROM missing_table",
	} {
		_, msg := run(t, sql, 1, "--demo", "explain", "--json")
		if !json.Valid([]byte(msg)) || !strings.Contains(msg, `"message"`) {
			t.Errorf("%s: %s", sql, msg)
		}
	}
	run(t, "", 2, "--demo", "explain")
	run(t, "SELECT 1", 2, "--demo", "explain", "--format", "csv")
	for _, flags := range [][]string{
		{"--file", ""}, {"-f", "one.sql", "--file", "-"}, {"--file", "-", "SELECT 1"}, {"SELECT 1", "SELECT 2"},
		{"--analyze"}, {"--limit", "1"}, {"--csv", "out.csv"},
		{"--interactive"}, {"--param", "id=1"}, {"--mask", "id"}, {"--input", "json"},
	} {
		_, msg := run(t, "SELECT 1", 2, append([]string{"--demo", "explain"}, flags...)...)
		if !json.Valid([]byte(msg)) {
			t.Errorf("%v: %s", flags, msg)
		}
	}
	for _, driver := range []string{"mysql", "mariadb", "sqlserver", "oracle", "cockroachdb"} {
		t.Setenv("LAZYDB_DSN", driver+"://user:never_print@host:badport/db")
		_, msg := run(t, "SELECT 1", 1, "explain", "--json")
		if !json.Valid([]byte(msg)) || !strings.Contains(msg, "unavailable for "+driver) || strings.Contains(msg, "never_print") {
			t.Errorf("expected a safe unsupported engine error for %s", driver)
		}
	}
}

func TestExplainPostgres(t *testing.T) {
	dsn := os.Getenv("LAZYDB_TEST_DSN")
	if dsn == "" {
		t.Skip("set LAZYDB_TEST_DSN to run PostgreSQL tests")
	}
	t.Setenv("LAZYDB_DSN", dsn)
	// Executing the query would divide by zero on the first row.
	const sql = "SELECT 1 / (n - 1) FROM generate_series(1, 5) AS n ORDER BY n"
	out, _ := run(t, sql, 0, "explain", "--json")
	checkHelpSchema(t, readCommandHelp(t, "explain").Forms[0].Result, out, true)
	type node struct {
		Type    string      `json:"Node Type"`
		Startup json.Number `json:"Startup Cost"`
		Total   json.Number `json:"Total Cost"`
		Plans   []node
	}
	var result struct {
		Driver string
		Plan   []struct{ Plan node }
	}
	if err := json.Unmarshal([]byte(out), &result); err != nil || result.Driver != "postgres" || len(result.Plan) != 1 {
		t.Fatalf("PostgreSQL plan = %s, %v", out, err)
	}
	root := result.Plan[0].Plan
	if root.Type == "" || root.Startup == "" || root.Total == "" || len(root.Plans) == 0 ||
		root.Plans[0].Total == "" || strings.Contains(out, "Actual Rows") {
		t.Fatal(out)
	}
	tree, _ := run(t, sql, 0, "explain", "--format", "table")
	if !strings.Contains(tree, "->") || !strings.Contains(tree, "cost=") {
		t.Fatal(tree)
	}
}
