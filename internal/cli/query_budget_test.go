package cli

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/lealencar/lazydb/internal/export"
)

func TestQueryBudgetExactCLI(t *testing.T) {
	isolatedCLI(t)
	const sql = `SELECT '🍐' AS "名", char(10,34,92,60,38) AS x`
	query := func(limit int, sql string, extra ...string) export.QueryJSON {
		t.Helper()
		args := []string{"--demo", "query", "--budget", strconv.Itoa(limit)}
		raw, _ := run(t, sql, 0, append(args, extra...)...)
		var got export.QueryJSON
		if json.Unmarshal([]byte(raw), &got) != nil || len(raw) != got.Estimated || got.Budget != limit || len(raw) > limit ||
			got.RowCount != len(got.Rows) || got.Truncated != (got.LimitedBy != "none") || !strings.HasSuffix(raw, "\n") {
			t.Fatal(limit, raw)
		}
		return got
	}
	full := query(999, sql, "--format", "json")
	if got := query(full.Estimated, sql); got.RowCount != 1 || got.Truncated || got.Estimated != full.Estimated ||
		*got.Rows[0][0] != "🍐" || *got.Rows[0][1] != "\n\"\\<&" {
		t.Fatal(got)
	}
	empty := query(full.Estimated-1, sql)
	if empty.RowCount != 0 || empty.LimitedBy != "budget" {
		t.Fatal(empty)
	}
	if got := query(empty.Estimated, sql); got.RowCount != 0 || !got.Truncated {
		t.Fatal(got)
	}
	run(t, sql, 1, "--demo", "query", "--budget", strconv.Itoa(empty.Estimated-1))
	if got := query(200, sql+" WHERE 0"); got.Truncated || got.RowCount != 0 || got.Rows == nil {
		t.Fatal(got)
	}
	if got := query(200, "SELECT id FROM orders ORDER BY id", "--limit", "2"); got.RowCount != 2 || got.LimitedBy != "rows" {
		t.Fatal(got)
	}
}

func TestQueryBudgetUsage(t *testing.T) {
	isolatedCLI(t)
	for _, extra := range [][]string{
		{"--format", "table"}, {"--format", "csv"}, {"--format", "markdown"},
		{"--page"}, {"--page-token", "private_value"}, {"--budget", "20"},
		{"--glossary", "private_value"}, {"--limit", "10001"},
	} {
		_, msg := run(t, "SELECT 1", 2, append([]string{"--demo", "query", "--budget", "500"}, extra...)...)
		if !strings.Contains(msg, "invalid_input") || strings.Contains(msg, "private_value") {
			t.Fatal(msg)
		}
	}
	for _, n := range []string{"0", "-1", "1.5", "", "private_value"} {
		_, msg := run(t, "SELECT 1", 2, "--demo", "query", "--json", "--budget", n)
		if !strings.Contains(msg, "invalid_input") || strings.Contains(msg, "private_value") {
			t.Fatal(msg)
		}
	}
}
