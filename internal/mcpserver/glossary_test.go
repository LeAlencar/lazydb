package mcpserver

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/lealencar/lazydb/internal/catalog"
)

const glossaryPolicy = `profile="private_value"
mode="catalog"
tools=["context"]
catalog=[{schema="main",table="orders"},{schema="main",table="customers"}]
annotations=[
 {schema="main",table="orders",terms=[{name="Checkout",synonyms=["Buyer"],definition="One order"}],business_relationships=[
   {description="Purchaser",columns=["customer_id"],target_table="customers",target_columns=["customer_id"]},
   {description="private_value",columns=["id"],target_table="pending_orders",target_columns=["id"]}]},
 {schema="main",table="orders",column="Total",terms=[{name="Buyer",definition="private_value"}]},
 {schema="main",table="customers",column="customer_id",terms=[{name="Buyer",definition="Account"}]},
 {schema="main",table="pending_orders",terms=[{name="Buyer",definition="private_value"}]}
]
`

func TestGlossaryPolicyVisibility(t *testing.T) {
	b := &changingRole{Backend: demo(t)}
	s, _ := connectPolicy(t, b, time.Second, loadPolicy(t, glossaryPolicy))
	assertTools(t, s, "context")
	buyer := args{"glossary": "buyer", "budget": 2048}
	search := func(in args) catalog.GlossaryResult {
		t.Helper()
		raw := call(t, s, "context", in, false)
		var r catalog.GlossaryResult
		if json.Unmarshal([]byte(raw), &r) != nil || r.Estimated != len(raw)+1 || r.Truncated || r.Partial ||
			strings.Contains(raw, "private_value") || strings.Contains(raw, "pending_orders") {
			t.Fatal(raw)
		}
		return r
	}
	if r := search(buyer); r.Total != 2 || !r.Ambiguous || len(r.Matches[1].Relationships) != 1 {
		t.Fatal(r)
	}
	if r := search(args{"glossary": "private_value", "budget": 2048}); r.Total != 0 || r.Ambiguous {
		t.Fatal(r)
	}
	b.revoked.Store(true)
	if r := search(buyer); r.Total != 1 || r.Ambiguous || r.Matches[0].Table != "orders" || len(r.Matches[0].Relationships) != 0 {
		t.Fatal(r)
	}
	if r := search(args{"glossary": "Purchaser", "budget": 2048}); r.Total != 0 {
		t.Fatal(r)
	}
	full := call(t, s, "context", args{"table": "orders", "budget": 2048}, false)
	if strings.Contains(full, "private_value") || strings.Contains(full, "customers") || strings.Contains(full, "omitted_glossary_entries") || !strings.Contains(full, "Checkout") {
		t.Fatal(full)
	}
	b.revoked.Store(false)
	if r := search(buyer); r.Total != 2 || len(r.Matches[1].Relationships) != 1 {
		t.Fatal(r)
	}
	b.unavailable.Store(true)
	call(t, s, "context", buyer, true)
}

func TestGlossaryPolicyLimits(t *testing.T) {
	s, _ := connectPolicy(t, demo(t), time.Second, loadPolicy(t, glossaryPolicy+"limits.max_bytes=200\n"))
	in := args{"glossary": "buyer", "budget": 5000}
	raw := call(t, s, "context", in, false)
	var r catalog.GlossaryResult
	if json.Unmarshal([]byte(raw), &r) != nil || r.Budget != 200 || r.Estimated != len(raw)+1 || r.Estimated > 200 || !r.Truncated || !r.Ambiguous || r.Total != 2 || len(r.Matches) != 0 {
		t.Fatal(raw)
	}
	tiny, _ := connectPolicy(t, demo(t), time.Second, loadPolicy(t, glossaryPolicy+"limits.max_bytes=30\n"))
	if msg := call(t, tiny, "context", in, true); msg != errOutputLimit.Error() {
		t.Fatal(msg)
	}
	slow, _ := connectPolicy(t, slowCatalog{demo(t)}, time.Second, loadPolicy(t, glossaryPolicy+"limits.timeout_ms=10\n"))
	checkToolError(t, slow, "context", in, "timeout", "review_timeout")
	for _, bad := range []string{
		strings.Replace(glossaryPolicy, `tools=["context"]`, `tools=["ping"]`, 1),
		strings.Replace(glossaryPolicy, `target_columns=["id"]`, `target_columns=[]`, 1),
		strings.Replace(glossaryPolicy, `name="Checkout"`, `sql="private_value"`, 1),
	} {
		if p, err := LoadPolicy(writePolicy(t, bad)); p != nil || err != errPolicy {
			t.Fatal("accepted invalid glossary policy")
		}
	}
}

func TestGlossaryDiscovery(t *testing.T) {
	isolatedDiscovery(t)
	const body = `[[connections]]
name="first"
profile="private_value_A"
mode="catalog"
tools=["context"]
catalog=[{schema="main",table="orders"}]
limits.max_rows=1
annotations=[
 {schema="main",table="orders",column="id",terms=[{name="Count",definition="Orders",metric="Count records."}]},
 {schema="main",table="orders",column="ref",description="Count by ref"},
 {schema="main",table="hidden",description="Count private_value"}]
[[connections]]
name="second"
profile="private_value_B"
mode="database-role"
tools=["context"]
[[connections]]
name="other"
profile="private_value_ungranted"
mode="database-role"
tools=["ping"]
`
	s, _ := discoverySession(t, t.Context(), body)
	// No profiles exist yet. Discovery and invalid input stay offline.
	if raw := call(t, s, "list_connections", args{}, false); strings.Contains(raw, "private_value") || strings.Contains(raw, "Count") {
		t.Fatal(raw)
	}
	for _, bad := range []args{
		{"glossary": "count"}, {"glossary": "count", "budget": 0}, {"glossary": "count", "budget": 1200, "limit": 2},
		{"glossary": "", "budget": 1200}, {"glossary": "  ", "budget": 1200}, {"glossary": strings.Repeat("費", 257), "budget": 1200},
		{"glossary": "\u3000\u00a0", "budget": 1200}, {"glossary": nil, "budget": 1200},
		{"glossary": "count", "budget": 1200, "depth": 1}, {"glossary": "count", "budget": 1200, "annotations": "private_value"},
	} {
		bad["connection"] = "first"
		checkToolError(t, s, "context", bad, "invalid_input", "correct_input")
	}
	in := args{"connection": "other", "glossary": "count", "budget": 1200}
	checkToolError(t, s, "context", in, "permission_denied", "check_permissions")
	discoveryDatabases(t)
	in["connection"] = "first"
	raw := call(t, s, "context", in, false)
	var r catalog.GlossaryResult
	if json.Unmarshal([]byte(raw), &r) != nil || r.Total != 2 || !r.Ambiguous || !r.Truncated || r.Partial || len(r.Matches) != 1 || r.Matches[0].Column != "id" ||
		!strings.Contains(raw, "Count records.") || strings.Contains(raw, "private_value") || strings.Contains(raw, "hidden") {
		t.Fatal(raw)
	}
	in["connection"] = "second"
	if raw := call(t, s, "context", in, false); !strings.Contains(raw, `"matches":[]`) || strings.Contains(raw, "Count") {
		t.Fatal(raw)
	}
}
