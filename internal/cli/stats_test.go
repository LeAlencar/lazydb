package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestStatsInputAndLimit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "totals.csv")
	if err := os.WriteFile(path, []byte("total\n"+strings.Repeat("0.10\n", 2500)+"\"\"\nNULL\n"), 0600); err != nil {
		t.Fatal(err)
	}
	out, _ := run(t, "", 0, "stats", "--input", "csv", "-f", path)
	if strings.TrimSpace(out) != `{"row_count":2502,"truncated":false,"columns":[{"name":"total","metrics":{"empty_count":1,"invalid_count":1,"max":"0.1","mean":"0.1","min":"0.1","null_count":0,"numeric_count":2500,"row_count":2502,"sum":"250"}}]}` {
		t.Fatal(out)
	}
	out, _ = run(t, "{\"amount\":1}\n{\"amount\":2}\n", 0, "stats", "--input", "jsonl", "--limit", "1", "--metrics", "sum")
	if strings.TrimSpace(out) != `{"row_count":1,"truncated":true,"columns":[{"name":"amount","metrics":{"sum":"1"}}]}` {
		t.Fatal(out)
	}
}

func TestStatsDistribution(t *testing.T) {
	const input = `[{"x":null},{"x":""},{"x":"NULL"},{"x":"1.0"},{"x":1},{"x":"1.0"},{"x":true}]`
	out, _ := run(t, input, 0, "stats", "--metrics", "null_count,empty_count", "--metrics", "invalid_count,distribution")
	if !strings.Contains(out, `"distribution":{"values":[{"value":"","count":1},{"value":"NULL","count":1},{"value":"1.0","count":2},{"value":"1","count":1},{"value":"true","count":1}],"other_count":0}`) ||
		!strings.Contains(out, `"empty_count":1,"invalid_count":2,"null_count":1`) {
		t.Fatal(out)
	}
	out, _ = run(t, `[{"x\u001b":"other"},{"x\u001b":"\u001b\n"}]`, 0, "stats", "--metrics", "distribution", "--format", "table")
	if strings.Contains(out, "\x1b") || !strings.Contains(out, "␛") || !strings.Contains(out, `"other"`) || !strings.Contains(out, `"\x1b\n"`) {
		t.Fatal(out)
	}
}

func TestStatsEmptyAndMasked(t *testing.T) {
	const input = `{"columns":["x"],"rows":[]}`
	const want = `{"row_count":0,"truncated":false,"columns":[{"name":"x","metrics":{"distribution":{"values":[],"other_count":0},"max":null,"mean":null,"min":null,"row_count":0,"sum":null}}]}`
	for _, args := range [][]string{{"stats"}, {"--demo", "stats", "query", "SELECT 1 AS x WHERE 0"}} {
		out, _ := run(t, input, 0, append(args, "--metrics", "row_count,min,max,sum,mean,distribution")...)
		if strings.TrimSpace(out) != want {
			t.Fatal(out)
		}
		run(t, input, 2, append(args, "--mask", "missing")...)
	}
	out, _ := run(t, `{"columns":["x","x"],"rows":[[null,123]]}`, 0, "stats", "--mask", "X")
	if strings.TrimSpace(out) != `{"row_count":1,"truncated":false,"columns":[]}` {
		t.Fatal(out)
	}
}

func TestStatsQueryStream(t *testing.T) {
	const sql = "WITH RECURSIVE seq(n) AS (SELECT 1 UNION ALL SELECT n+1 FROM seq WHERE n < 100003) SELECT n, 'private' AS token FROM seq"
	out, _ := run(t, sql, 0, "--demo", "stats", "query", "--timeout", "2m", "--mask", "TOKEN", "--metrics", "sum,mean,distribution")
	if !strings.Contains(out, `"row_count":100003,"truncated":false`) || !strings.Contains(out, `"other_count":99993`) ||
		!strings.Contains(out, `"mean":"50002","sum":"5000350006"`) || strings.Contains(out, "token") || strings.Contains(out, "private") {
		t.Fatal(out)
	}
	path := filepath.Join(t.TempDir(), "query.sql")
	if err := os.WriteFile(path, []byte(sql), 0600); err != nil {
		t.Fatal(err)
	}
	out, _ = run(t, "", 0, "--demo", "stats", "query", "-f", path, "--column", "n", "--limit", "256", "--metrics", "sum")
	if strings.TrimSpace(out) != `{"row_count":256,"truncated":true,"columns":[{"name":"n","metrics":{"sum":"32896"}}]}` {
		t.Fatal(out)
	}
	for _, sql := range []string{"DELETE FROM orders", "SELECT 1; SELECT 2", "SELECT private FROM orders"} {
		_, msg := run(t, sql, 1, "--demo", "stats", "query", "--mask", "private", "--json")
		if !json.Valid([]byte(msg)) || strings.Contains(msg, "private") {
			t.Fatal(msg)
		}
	}
}

func TestStatsUsageAndDiscovery(t *testing.T) {
	isolatedCLI(t)
	for _, args := range [][]string{
		{"stats", "--demo"}, {"stats", "--timeout", "1s"}, {"stats", "SELECT 1"}, {"stats", "--file", ""},
		{"stats", "--column", ""}, {"stats", "--column", "X"}, {"stats", "--column", "x", "--column", "x"},
		{"stats", "--metrics", ""}, {"stats", "--metrics", "mean,unknown"}, {"stats", "--metrics", "sum,sum"},
		{"stats", "--limit", "0"}, {"stats", "--interactive"}, {"stats", "--csv", "out.csv"},
		{"stats", "query", "--input", "csv"}, {"stats", "query", "SELECT 1", "-f", "-"}, {"stats", "query", ""},
		{"query", "--column", "x"}, {"render", "--metrics", "sum"},
	} {
		_, msg := run(t, `[{"x":"private"}]`, 2, append(args, "--json")...)
		if !json.Valid([]byte(msg)) || strings.Contains(msg, "private") {
			t.Fatal(args, msg)
		}
	}
	for _, input := range []string{"", "[]", `{"columns":["x","x"],"rows":[]}`} {
		run(t, input, 2, "stats")
	}
	out, _ := run(t, "", 0, "--help", "--json")
	var help struct{ Stats struct{ Metrics []string } }
	if err := json.Unmarshal([]byte(out), &help); err != nil || !slices.Contains(help.Stats.Metrics, "distribution") ||
		!strings.Contains(out, `"name":"stats"`) || !strings.Contains(out, `"name":"stats query"`) {
		t.Fatal("missing stats discovery", err)
	}
}
