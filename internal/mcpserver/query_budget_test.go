package mcpserver

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestQueryBudgetTool(t *testing.T) {
	s, _ := connect(t, demo(t), time.Second)
	list, err := s.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range list.Tools {
		if tool.Name == "query" {
			in, _ := json.Marshal(tool.InputSchema)
			out, _ := json.Marshal(tool.OutputSchema)
			if !strings.Contains(string(in), `"budget"`) || !strings.Contains(string(out), `"estimated_tokens"`) || !strings.Contains(string(out), `"limited_by"`) {
				t.Fatal("missing query budget discovery")
			}
		}
	}
	const sql = `SELECT '東京' AS "名", NULL AS "名", char(34,92,10,60,38) AS x`
	for _, a := range []args{
		{"budget": 0}, {"budget": -1}, {"budget": 1.5}, {"budget": nil},
		{"budget": 200, "page": true}, {"budget": 200, "page_token": "private_value"}, {"budget": 200, "limit": 201},
	} {
		a["sql"] = sql
		checkToolError(t, s, "query", a, "invalid_input", "correct_input")
	}
	if msg := call(t, s, "query", args{"sql": sql, "budget": 1}, true); !strings.Contains(msg, "increase the budget") {
		t.Fatal(msg)
	}
	raw := call(t, s, "query", args{"sql": sql, "budget": 999}, false)
	var full queryResult
	if json.Unmarshal([]byte(raw), &full) != nil || full.Estimated != len(raw) || full.Truncated || full.RowCount != 1 ||
		full.LimitedBy != "none" || full.Rows[0][1] != nil || *full.Rows[0][2] != "\"\\\n<&" {
		t.Fatal(raw)
	}
	// The compact MCP structured content has no CLI newline. Even a tied
	// server byte cap must admit a result that fits exactly.
	for _, delta := range []int{0, -1} {
		limit := len(raw) + delta
		p := loadPolicy(t, queryGrant+fmt.Sprintf("limits.max_bytes=%d", limit))
		capped, _ := connectPolicy(t, demo(t), time.Second, p)
		raw := call(t, capped, "query", args{"sql": sql, "budget": limit}, false)
		var got queryResult
		if json.Unmarshal([]byte(raw), &got) != nil || got.Budget != limit || got.Estimated != len(raw) || len(raw) > limit ||
			got.RowCount != 1+delta || got.Truncated != (delta != 0) || delta != 0 && got.LimitedBy != "bytes" {
			t.Fatal(limit, raw)
		}
	}
}

func TestQueryBudgetLimits(t *testing.T) {
	p := loadPolicy(t, queryGrant+"limits.max_rows=2\nlimits.max_bytes=256")
	s, _ := connectPolicy(t, demo(t), time.Second, p)
	const sql = "SELECT id, printf('%96s', 'x') AS label FROM orders ORDER BY id"
	checkToolError(t, s, "query", args{"sql": sql, "budget": 500, "limit": 3}, "invalid_input", "correct_input")
	if got := call(t, s, "query", args{"sql": sql}, true); got != errOutputLimit.Error() {
		t.Fatal("unbudgeted policy response changed", got)
	}
	for _, tc := range []struct {
		sql          string
		budget, rows int
		reason       string
	}{
		{sql, 500, 1, "bytes"},
		{sql, 200, 0, "budget"},
		{"SELECT id FROM orders ORDER BY id", 500, 2, "rows"},
		{"SELECT printf('%300s','') AS x", 500, 0, "bytes"},
	} {
		raw := call(t, s, "query", args{"sql": tc.sql, "budget": tc.budget}, false)
		var got queryResult
		if json.Unmarshal([]byte(raw), &got) != nil || got.Budget != min(256, tc.budget) || got.Estimated != len(raw) || len(raw) > got.Budget ||
			got.RowCount != tc.rows || !got.Truncated || got.LimitedBy != tc.reason || got.NextPageToken != "" {
			t.Fatal(tc, raw)
		}
	}
	tiny, _ := connectPolicy(t, demo(t), time.Second, loadPolicy(t, queryGrant+"limits.max_bytes=50"))
	if msg := call(t, tiny, "query", args{"sql": sql, "budget": 500}, true); msg != errOutputLimit.Error() {
		t.Fatal(msg)
	}
	unrestricted, _ := connect(t, demo(t), time.Second)
	raw := call(t, unrestricted, "query", args{"sql": "SELECT printf('%1100000s','') AS x", "budget": maxBytes + 1}, false)
	var got queryResult
	if json.Unmarshal([]byte(raw), &got) != nil || got.Budget != maxBytes || got.RowCount != 0 || !got.Truncated || got.LimitedBy != "bytes" {
		t.Fatal("server cap did not apply to an oversized first row")
	}
}

func TestQueryBudgetTaskAccounting(t *testing.T) {
	isolatedDiscovery(t)
	g := budgetGrant(t, GrantBudget{Calls: 3, Rows: 3, Bytes: 256})
	s, _ := connectPolicy(t, demo(t), time.Second, grantPolicy(t, g))
	in := args{"sql": "SELECT id, printf('%80s','') AS x FROM orders ORDER BY id", "budget": 500}
	raw := call(t, s, "query", in, false)
	var got queryResult
	if json.Unmarshal([]byte(raw), &got) != nil || got.Budget != 256 || got.RowCount != 1 || got.LimitedBy != "bytes" {
		t.Fatal(raw)
	}
	if left := budgetRemaining(t, g); *left.Rows != 2 || *left.Bytes != int64(256-len(raw)) || *left.Calls != 2 {
		t.Fatal("wrong charge for a partial preview")
	}
	budgetDenial(t, s, "query", in, "bytes_exhausted")
}

func TestQueryBudgetDiscoveryAndReview(t *testing.T) {
	isolatedDiscovery(t)
	discoveryDatabases(t)
	s, _ := discoverySession(t, t.Context(), discoveryGrants)
	const sql = "SELECT printf('%300s','') AS x FROM orders ORDER BY id"
	in := args{"connection": "catalog", "sql": sql, "budget": 900}
	checkToolError(t, s, "query", in, "permission_denied", "check_permissions")
	in["connection"] = "sales"
	raw := call(t, s, "query", in, false)
	var got queryResult
	if json.Unmarshal([]byte(raw), &got) != nil || got.Budget != 512 || got.LimitedBy != "bytes" || got.RowCount != 1 {
		t.Fatal(raw)
	}
	w := workspace{
		policy: loadPolicy(t, queryGrant+"limits.max_bytes=512"),
		review: (&reviewSession{demo: true}).bind("sales"),
	}
	for _, budget := range []int{200, 900} {
		op, err := w.operation(t.Context(), "query", queryArgs{SQL: sql, Limit: 2, Budget: budget})
		if err != nil || op.Rows != 2 || op.ResultBytes != int64(min(512, budget)) {
			t.Fatal("review did not show the tighter limit", err)
		}
	}
}
