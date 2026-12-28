package mcpserver

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/lealencar/lazydb/internal/catalog"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
)

func TestFocusTool(t *testing.T) {
	s, _ := connect(t, demo(t), time.Second)
	list, err := s.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range list.Tools {
		if tool.Name != "context" {
			continue
		}
		input, _ := json.Marshal(tool.InputSchema)
		output, _ := json.Marshal(tool.OutputSchema)
		if !strings.Contains(string(input), `"budget":["table"]`) || !strings.Contains(string(output), `"estimated_tokens"`) ||
			!strings.Contains(string(output), `"primary_key"`) || strings.Contains(string(input), "annotations") {
			t.Fatalf("wrong tool schema: %s %s", input, output)
		}
	}
	for _, a := range []args{
		{"budget": 1200}, {"table": "orders", "budget": nil}, {"table": "orders", "budget": 0},
		{"table": "orders", "budget": 1.5}, {"table": "orders", "budget": -1}, {"table": "orders", "budget": 1},
		{"table": "orders", "budget": 1200, "limit": 201}, {"table": "orders", "budget": 1200, "depth": 4},
		{"table": "orders", "budget": 1200, "annotations": "private_value"},
	} {
		checkToolError(t, s, "context", a, "invalid_input", "correct_input")
	}
	if got := call(t, s, "context", args{"table": "orders", "budget": 1}, true); !strings.Contains(got, "increase budget") {
		t.Fatal(got)
	}
	a := args{"table": "customers", "depth": 1, "budget": 1200}
	data := call(t, s, "context", a, false)
	var r catalog.Focused
	if json.Unmarshal([]byte(data), &r) != nil || r.Estimated != len(data)+1 || r.Budget != 1200 || r.Truncated ||
		r.Partial || len(r.Tables) != 2 || r.Tables[0].Table != "customers" || len(r.Keys) != 1 || r.Keys[0].From != "orders" || r.Keys[0].To != "customers" ||
		strings.Contains(data, "São Paulo") || call(t, s, "context", a, false) != data {
		t.Fatal(data)
	}
}

func TestFocusVisibilityBeforeRanking(t *testing.T) {
	const body = `profile="reader"
mode="catalog"
tools=["context"]
catalog=[{schema="main",table="orders"}]
annotations=[
 {schema="main",table="orders",description="Vendas <&>"},
 {schema="main",table="orders",column="status",sensitivity="internal"},
 {schema="main",table="orders",column="Status",description="private_value"},
 {schema="main",table="customers",description="private_value"},
 {schema="other",table="orders",sensitivity="private_value"}
]
`
	s, _ := connectPolicy(t, demo(t), time.Second, loadPolicy(t, body))
	plain := call(t, s, "context", args{"table": "orders"}, false)
	if strings.Contains(plain, "internal") || strings.Contains(plain, "Vendas") || strings.Contains(plain, "budget") {
		t.Fatal(plain)
	}
	call(t, s, "context", args{"table": "customers", "budget": 2048}, true)
	data := call(t, s, "context", args{"table": "orders", "budget": 2048, "depth": 3}, false)
	var r catalog.Focused
	if json.Unmarshal([]byte(data), &r) != nil || len(r.Tables) != 1 || r.Total != 1 || len(r.Keys) > 0 || r.Partial || r.Truncated ||
		r.OmittedKeys != 0 || r.OmittedDescriptions != 0 || r.Estimated != len(data)+1 ||
		r.Tables[0].Description != "Vendas <&>" || !strings.Contains(data, "internal") || strings.Contains(data, "private_value") || strings.Contains(data, "customers") {
		t.Fatal(data)
	}
	for _, bad := range []string{
		strings.Replace(body, "context", "tables", 1),
		strings.Replace(body, `column="Status"`, `column="status"`, 1),
		strings.Replace(body, `description="Vendas <&>"`, `bad="private_value"`, 1),
	} {
		if p, err := LoadPolicy(writePolicy(t, bad)); p != nil || err != errPolicy {
			t.Fatal("accepted invalid annotations")
		}
	}
}

func TestFocusPolicyLimits(t *testing.T) {
	const base = "profile='x'\nmode='database-role'\ntools=['context']\n"
	s, _ := connectPolicy(t, demo(t), time.Second, loadPolicy(t, base+"limits.max_bytes=400\nlimits.max_rows=1"))
	data := call(t, s, "context", args{"table": "orders", "budget": 5000, "depth": 3}, false)
	var r catalog.Focused
	if json.Unmarshal([]byte(data), &r) != nil || r.Budget != 400 || len(data) > 400 || r.Total != 2 || len(r.Tables) != 1 ||
		!r.Truncated || !r.Partial || r.OmittedColumns == 0 || strings.Contains(data, "customers") {
		t.Fatal(data)
	}
	checkToolError(t, s, "context", args{"table": "orders", "budget": 1200, "limit": 2}, "invalid_input", "correct_input")
	tiny, _ := connectPolicy(t, demo(t), time.Second, loadPolicy(t, base+"limits.max_bytes=50"))
	if msg := call(t, tiny, "context", args{"table": "orders", "budget": 1200}, true); msg != errOutputLimit.Error() {
		t.Fatal(msg)
	}
	slow, _ := connectPolicy(t, slowCatalog{demo(t)}, time.Second, loadPolicy(t, base+"limits.timeout_ms=10"))
	checkToolError(t, slow, "context", args{"table": "orders", "budget": 1200}, "timeout", "review_timeout")
}

type slowCatalog struct{ db.Backend }

func (slowCatalog) ListTables(ctx context.Context, _ string) ([]db.TableInfo, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestFocusDiscoveryGrant(t *testing.T) {
	isolatedDiscovery(t)
	discoveryDatabases(t)
	const grants = `[[connections]]
name="one"
profile="private_value_A"
mode="catalog"
tools=["context"]
catalog=[{schema="main",table="orders"}]
annotations=[{schema="main",table="orders",description="visible"},{schema="main",table="hidden",description="private_value"}]
limits.max_rows=1
[[connections]]
name="two"
profile="private_value_B"
mode="database-role"
tools=["context"]
`
	s, _ := discoverySession(t, t.Context(), grants)
	in := args{"connection": "one", "table": "orders", "budget": 2048}
	data := call(t, s, "context", in, false)
	if !strings.Contains(data, "visible") || !strings.Contains(data, `"total_tables":1`) ||
		strings.Contains(data, "private_value") || strings.Contains(data, "hidden") {
		t.Fatal(data)
	}
	checkToolError(t, s, "context", args{"connection": "one", "table": "orders", "budget": 2048, "limit": 2}, "invalid_input", "correct_input")
	in["connection"] = "two"
	if got := call(t, s, "context", in, false); strings.Contains(got, "visible") || !strings.Contains(got, "hidden") {
		t.Fatal(got)
	}
}

func TestFocusTaskGrant(t *testing.T) {
	isolatedDiscovery(t)
	if err := config.Save(&config.Config{Connections: []config.Connection{{Name: "reader", Env: "LAZYDB_GRANT_FIXTURE"}}}); err != nil {
		t.Fatal(err)
	}
	g, err := CreateGrant(GrantScope{Profile: "reader", Task: "schema", Tools: []string{"context"}, TimeoutMS: 5000, MaxRows: 1, MaxBytes: 500}, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	s, _ := connectPolicy(t, demo(t), time.Second, grantPolicy(t, g))
	assertTools(t, s, "context")
	in := args{"table": "orders", "budget": 2000}
	if data := call(t, s, "context", in, false); len(data) > 500 || strings.Contains(data, "customers") || !strings.Contains(data, `"truncated":true`) {
		t.Fatal(data)
	}
	if _, err := RevokeGrant(g.ID); err != nil {
		t.Fatal(err)
	}
	checkToolError(t, s, "context", in, "permission_denied", "check_permissions")
}
