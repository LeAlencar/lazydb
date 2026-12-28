package mcpserver

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lealencar/lazydb/internal/db"
)

func TestIncrementalContextSession(t *testing.T) {
	b := demo(t)
	s, _ := connect(t, b, time.Second)
	var first sessionSnapshot
	data := call(t, s, "context", args{"snapshot": true, "table": "orders"}, false)
	if json.Unmarshal([]byte(data), &first) != nil || first.ID == "" || first.Version != 1 || first.Limit != 20 || len(first.Tables) != 2 || strings.Contains(data, "Marina") {
		t.Fatal(data)
	}
	for _, a := range []args{
		{"snapshot": true, "glossary": "sales", "budget": 500}, {"since": first.ID, "glossary": "sales", "budget": 500},
		{"snapshot": "private_value"}, {"since": ""}, {"since": "private_value"}, {"since": nil}, {"since": strings.Repeat("x", 129)},
		{"snapshot": true, "table": "orders", "budget": 500}, {"since": first.ID, "table": "orders", "budget": 500},
		{"since": first.ID}, {"since": first.ID, "table": "orders", "depth": 0}, {"since": first.ID, "table": "orders", "limit": 1},
		{"since": first.ID, "table": "orders", "schema": "private_value"},
	} {
		checkToolError(t, s, "context", a, "invalid_input", "correct_input")
	}
	again := args{"since": first.ID, "table": "orders"}
	other, _ := connect(t, b, time.Second)
	checkToolError(t, other, "context", again, "invalid_input", "correct_input")
	out := call(t, s, "context", again, false)
	if !strings.Contains(out, `"state":"unchanged"`) || strings.Contains(out, "customer_id") || strings.Contains(out, first.ID) {
		t.Fatal(out)
	}
	var next sessionDelta
	out = call(t, s, "context", args{"since": first.ID, "table": "orders", "snapshot": true}, false)
	if json.Unmarshal([]byte(out), &next) != nil || next.ID == "" || next.ID == first.ID || next.State != "unchanged" {
		t.Fatal(out)
	}
	checkToolError(t, s, "context", again, "invalid_input", "correct_input")
	call(t, s, "context", args{"since": next.ID, "table": "orders"}, false)
}

func TestIncrementalContextDiscovery(t *testing.T) {
	isolatedDiscovery(t)
	discoveryDatabases(t)
	const grants = `[[connections]]
name="one"
profile="private_value_A"
mode="catalog"
tools=["context"]
catalog=[{schema="main",table="orders"}]
annotations=[{schema="main",table="orders",description="private_value"}]
limits.max_rows=1
[[connections]]
name="two"
profile="private_value_B"
mode="database-role"
tools=["context"]
`
	s, _ := discoverySession(t, t.Context(), grants)
	var snap sessionSnapshot
	data := call(t, s, "context", args{"connection": "one", "snapshot": true}, false)
	if json.Unmarshal([]byte(data), &snap) != nil || snap.ID == "" || snap.Limit != 1 || len(snap.Tables) != 1 || strings.Contains(data, "private_value") || strings.Contains(data, "hidden") {
		t.Fatal(data)
	}
	checkToolError(t, s, "context", args{"connection": "two", "since": snap.ID, "limit": 1}, "invalid_input", "correct_input")
	checkToolError(t, s, "context", args{"connection": "one", "since": snap.ID, "limit": 2}, "invalid_input", "correct_input")
	data = call(t, s, "context", args{"connection": "one", "since": snap.ID}, false)
	if !strings.Contains(data, `"state":"unchanged"`) {
		t.Fatal(data)
	}
}

type shrinkingCatalog struct {
	db.Backend
	hide atomic.Bool
}

func (b *shrinkingCatalog) ListTables(ctx context.Context, schema string) ([]db.TableInfo, error) {
	all, err := b.Backend.ListTables(ctx, schema)
	if b.hide.Load() && len(all) > 0 {
		return all[1:], err
	}
	return all, err
}

func TestIncrementalContextVisibilityAndLimits(t *testing.T) {
	const body = `profile="reader"
mode="catalog"
tools=["context"]
catalog=[{schema="main",table="orders"},{schema="main",table="customers"}]
`
	b := &shrinkingCatalog{Backend: demo(t)}
	s, _ := connectPolicy(t, b, time.Second, loadPolicy(t, body))
	var snap sessionSnapshot
	data := call(t, s, "context", args{"snapshot": true, "table": "orders", "depth": 0}, false)
	if json.Unmarshal([]byte(data), &snap) != nil || snap.ID == "" || !strings.Contains(data, "customers") {
		t.Fatal(data)
	}
	b.hide.Store(true)
	msg := call(t, s, "context", args{"since": snap.ID, "table": "orders", "depth": 0}, true)
	if strings.Contains(msg, "customers") || strings.Contains(msg, snap.ID) {
		t.Fatal(msg)
	}
	tiny, _ := connectPolicy(t, demo(t), time.Second, loadPolicy(t, body+"limits.max_bytes=50"))
	if msg := call(t, tiny, "context", args{"snapshot": true}, true); msg != errOutputLimit.Error() {
		t.Fatal(msg)
	}
	slow, _ := connectPolicy(t, slowCatalog{demo(t)}, time.Second, loadPolicy(t, body+"limits.timeout_ms=10"))
	checkToolError(t, slow, "context", args{"snapshot": true}, "timeout", "review_timeout")
}

type changingColumn struct {
	db.Backend
	typ atomic.Value
}

func (b *changingColumn) DescribeTable(ctx context.Context, schema, table string) ([]db.ColumnInfo, error) {
	cols, err := b.Backend.DescribeTable(ctx, schema, table)
	if typ, ok := b.typ.Load().(string); ok && table == "orders" && len(cols) > 0 {
		cols[0].DataType = typ
	}
	return cols, err
}

func TestIncrementalContextChangeAndFailedSave(t *testing.T) {
	b := &changingColumn{Backend: demo(t)}
	const policy = "profile='reader'\nmode='database-role'\ntools=['context']\nlimits.max_bytes=2048"
	s, _ := connectPolicy(t, b, time.Second, loadPolicy(t, policy))
	var first sessionSnapshot
	data := call(t, s, "context", args{"snapshot": true}, false)
	if json.Unmarshal([]byte(data), &first) != nil || first.ID == "" {
		t.Fatal(data)
	}
	in := args{"since": first.ID, "snapshot": true}
	b.typ.Store(strings.Repeat("x", 2048))
	if msg := call(t, s, "context", in, true); msg != errOutputLimit.Error() {
		t.Fatal(msg)
	}
	b.typ.Store("BIGINT")
	var d sessionDelta
	data = call(t, s, "context", in, false)
	if json.Unmarshal([]byte(data), &d) != nil || d.State != "changed" || d.ID == "" || d.Count() != 1 || len(d.Changed) != 1 ||
		d.Changed[0].Columns == nil || len(d.Changed[0].Columns.Changed) != 1 || d.Changed[0].Columns.Changed[0].Type != "BIGINT" ||
		strings.Contains(data, "customers") || strings.Contains(data, "pending_orders") {
		t.Fatal(data)
	}
}
