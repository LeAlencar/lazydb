package mcpserver

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lealencar/lazydb/internal/catalog"
	"github.com/lealencar/lazydb/internal/db"
)

func TestCatalogTools(t *testing.T) {
	s, _ := connect(t, demo(t), time.Second)
	for _, tc := range []struct {
		args  args
		names []string
		total int
	}{
		{args{"limit": 2}, []string{"customers", "orders"}, 3},
		{args{"table": "orders", "depth": 0}, []string{"orders"}, 1},
		{args{"schema": "main", "table": "customers"}, []string{"customers", "orders"}, 2},
		{args{"table": "orders", "limit": 1, "depth": 1}, []string{"orders"}, 2},
	} {
		data := call(t, s, "context", tc.args, false)
		var snap catalog.Snapshot
		if err := json.Unmarshal([]byte(data), &snap); err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, t := range snap.Tables {
			names = append(names, t.Table)
		}
		if !slices.Equal(names, tc.names) || snap.Total != tc.total || snap.Truncated != (len(names) < tc.total) || snap.Partial ||
			strings.Contains(data, `"default"`) || strings.Contains(data, "São Paulo") {
			t.Fatalf("context(%v): %s", tc.args, data)
		}
		if table, ok := tc.args["table"]; ok {
			if snap.Scope == nil || snap.Scope.Table != table {
				t.Fatalf("context returned wrong scope: %s", data)
			}
		} else if snap.Scope != nil {
			t.Fatalf("unexpected scope: %s", data)
		}
	}
	data := call(t, s, "join", args{"from": "main.customers", "to": "orders"}, false)
	var result catalog.JoinResult
	if err := json.Unmarshal([]byte(data), &result); err != nil || result.Driver != "sqlite" ||
		result.Ambiguous || result.Truncated || len(result.Paths) != 1 || len(result.Paths[0].Steps) != 1 ||
		!result.Paths[0].Steps[0].Reverse || !strings.Contains(result.Paths[0].SQL, `JOIN "main"."orders"`) {
		t.Fatalf("%s: %v", data, err)
	}
}

func TestCatalogToolErrors(t *testing.T) {
	s, _ := connect(t, demo(t), time.Second)
	for _, in := range []args{
		{"table": "private_value"}, {"table": ""}, {"depth": 0}, {"depth": 1}, {"table": "orders", "depth": -1},
		{"table": "orders", "depth": 4}, {"table": "orders", "depth": nil}, {"limit": 0}, {"limit": 201},
		{"dsn": "private_value"}, {"offset": 1},
	} {
		call(t, s, "context", in, true)
	}
	for _, in := range []args{
		{"from": "private_value"}, {"from": "orders", "to": "private_value"}, {"from": "orders", "to": "."},
		{"from": "orders", "to": "customers", "conn": "private_value"}, {"from": "orders", "to": "customers", "limit": 10},
	} {
		call(t, s, "join", in, true)
	}
	if got := call(t, s, "join", args{"from": "orders", "to": "pending_orders"}, true); !strings.Contains(got, "no declared foreign key path") {
		t.Fatalf("unexpected disconnected endpoint error: %s", got)
	}
}

type multipleKeys struct{ db.Backend }

func (b multipleKeys) ListForeignKeys(_ context.Context, _, table string) ([]db.ForeignKey, error) {
	if table != "orders" {
		return []db.ForeignKey{}, nil
	}
	var keys []db.ForeignKey
	for _, name := range []string{"billing", "shipping"} {
		keys = append(keys, db.ForeignKey{Name: name, Schema: "main", Table: "customers", Columns: []string{name + "_id", "tenant"}, References: []string{"id", "organization"}})
	}
	return keys, nil
}

func TestJoinAmbiguousComposite(t *testing.T) {
	s, _ := connect(t, multipleKeys{demo(t)}, time.Second)
	data := call(t, s, "join", args{"schema": "main", "from": "customers", "to": "orders"}, false)
	var result catalog.JoinResult
	if err := json.Unmarshal([]byte(data), &result); err != nil || !result.Ambiguous || result.Truncated || len(result.Paths) != 2 {
		t.Fatalf("%s: %v", data, err)
	}
	for i, path := range result.Paths {
		if len(path.Steps) != 1 {
			t.Fatal(data)
		}
		step := path.Steps[0]
		if !step.Reverse || step.Key != []string{"billing", "shipping"}[i] ||
			!slices.Equal(step.Columns, []string{"id", "organization"}) ||
			!slices.Equal(step.Targets, []string{step.Key + "_id", "tenant"}) {
			t.Fatal(data)
		}
	}
}

type largeCatalog struct{ db.Backend }

func (b largeCatalog) DescribeTable(context.Context, string, string) ([]db.ColumnInfo, error) {
	return []db.ColumnInfo{{Name: strings.Repeat("X", maxBytes)}}, nil
}

func TestCatalogByteLimit(t *testing.T) {
	s, _ := connect(t, largeCatalog{demo(t)}, 5*time.Second)
	if got := call(t, s, "context", args{"limit": 1}, true); got != errTooLarge.Error() {
		t.Fatal(got)
	}
	call(t, s, "ping", args{}, false)
}
