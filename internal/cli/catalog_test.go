package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lealencar/lazydb/internal/catalog"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
)

func TestCatalogSnapshot(t *testing.T) {
	b, err := db.Open(t.Context(), db.DemoDSN, true)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	var out bytes.Buffer
	p := printer{out: &out, machine: true, width: 80}
	if err := p.catalog(t.Context(), b, "context", nil, 2, "", 1); err != nil {
		t.Fatal(err)
	}
	var snap catalog.Snapshot
	if err := json.Unmarshal(out.Bytes(), &snap); err != nil {
		t.Fatal(err)
	}
	if snap.Driver != "sqlite" || snap.Schema != "main" || !snap.Truncated || snap.Total != 3 || len(snap.Tables) != 2 {
		t.Fatal(out.String())
	}
	orders := snap.Tables[1]
	if orders.Schema != "main" || orders.Table != "orders" || len(orders.Columns) != 4 || !orders.Columns[0].Primary || orders.Columns[0].Type != "INTEGER" || len(orders.Keys) != 1 || orders.Keys[0].Table != "customers" {
		t.Fatal(out.String())
	}
	if strings.Contains(out.String(), "Marina") || strings.Contains(out.String(), `"default"`) {
		t.Fatal("unexpected sample or expression")
	}
	out.Reset()
	p.machine = false
	if err := p.catalog(t.Context(), b, "context", []string{"main"}, 2, "", 1); err != nil || !strings.Contains(out.String(), "main.orders") || !strings.Contains(out.String(), "truncated") {
		t.Fatal(out.String(), err)
	}
	out.Reset()
	if err := p.catalog(t.Context(), b, "join", []string{"customers", "orders"}, 200, "", 1); err != nil || !strings.Contains(out.String(), `JOIN "main"."orders" t1`) || !strings.Contains(out.String(), `t0."customer_id" = t1."customer_id"`) {
		t.Fatal(out.String(), err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	out.Reset()
	if err := p.catalog(ctx, b, "context", nil, 2, "", 1); err == nil || out.Len() > 0 {
		t.Fatal("canceled snapshot must not produce partial results")
	}
}

func TestCatalogCompositePath(t *testing.T) {
	file := filepath.Join(t.TempDir(), "sales.db")
	if err := os.WriteFile(file, nil, 0600); err != nil {
		t.Fatal(err)
	}
	b, err := db.Open(t.Context(), config.SQLiteDSN(file), false)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	for _, sql := range []string{
		`CREATE TABLE "Sto""re" (b INTEGER,a INTEGER,PRIMARY KEY(a,b)) WITHOUT ROWID`,
		`CREATE TABLE "Sale.order" (id INTEGER PRIMARY KEY, x INTEGER,y INTEGER, FOREIGN KEY(y,x) REFERENCES "Sto""re")`,
		`CREATE TABLE lines (sale INTEGER REFERENCES "sale.ORDER"(id))`,
		`CREATE TABLE refund (sale INTEGER REFERENCES "Sale.order"(id), replacement INTEGER REFERENCES "Sale.order"(id))`,
		`CREATE TABLE standalone (id INTEGER PRIMARY KEY)`,
		`INSERT INTO "Sto""re" VALUES(7,3)`,
		`INSERT INTO "Sale.order" VALUES(9,7,3)`,
		`INSERT INTO lines VALUES(9)`,
	} {
		if _, err := b.ExecuteQuery(t.Context(), sql); err != nil {
			t.Fatal(sql, err)
		}
	}
	var out bytes.Buffer
	p := printer{out: &out, machine: true}
	if err := p.catalog(t.Context(), b, "join", []string{"main", `Sto"re`, "lines"}, 200, "", 1); err != nil {
		t.Fatal(err)
	}
	var got catalog.JoinResult
	if err := json.Unmarshal(out.Bytes(), &got); err != nil || len(got.Paths) != 1 || got.Ambiguous || got.Truncated {
		t.Fatal(out.String(), err)
	}
	path := got.Paths[0]
	if len(path.Steps) != 2 || !path.Steps[0].Reverse || !slices.Equal(path.Steps[0].Columns, []string{"a", "b"}) || !slices.Equal(path.Steps[0].Targets, []string{"y", "x"}) {
		t.Fatal(out.String())
	}
	rows, err := b.ReadQuery(t.Context(), path.SQL, 2)
	if err != nil || len(rows.Rows) != 1 || rows.Rows[0][0] != "7" {
		t.Fatal(path.SQL, err)
	}
	sale, refund := catalog.Name{Schema: "main", Table: "Sale.order"}, catalog.Name{Schema: "main", Table: "refund"}
	paths, err := catalog.FindJoins(t.Context(), b, sale, refund)
	if err != nil || !paths.Ambiguous || len(paths.Paths) != 2 || paths.Paths[0].SQL == paths.Paths[1].SQL {
		t.Fatal(paths, err)
	}
	for name, want := range map[string]string{"standalone": "no foreign key path", "missing": "missing or not visible"} {
		if _, err := catalog.FindJoins(t.Context(), b, sale, catalog.Name{Schema: "main", Table: name}); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatal(err)
		}
	}
}

func TestScopedContextCLI(t *testing.T) {
	t.Setenv("LAZYDB_DSN", "")
	out, _ := run(t, "", 0, "--demo", "context", "--table", "customers", "--json")
	var got catalog.Snapshot
	if err := json.Unmarshal([]byte(out), &got); err != nil || got.Scope == nil ||
		got.Scope.Table != "customers" || got.Scope.Depth != 1 || got.Truncated || got.Partial ||
		len(got.Tables) != 2 || got.Tables[0].Table != "customers" || got.Tables[1].Table != "orders" {
		t.Fatalf("incoming relationship missing from context: %s, %v", out, err)
	}
	out, _ = run(t, "", 0, "--demo", "context", "main", "--table", "orders", "--depth", "0", "--format", "table")
	if !strings.Contains(out, "main.orders") || strings.Contains(out, "pending_orders") || strings.Contains(out, "truncated") {
		t.Fatal(out)
	}
	out, _ = run(t, "", 0, "--demo", "context", "main", "--table", "orders", "--depth", "3", "--limit", "1", "--format", "table")
	if !strings.Contains(out, "Partial") || !strings.Contains(out, "truncated") {
		t.Fatal(out)
	}
	_, stderr := run(t, "", 1, "--demo", "context", "--table", "missing", "--json")
	if !json.Valid([]byte(stderr)) || !strings.Contains(stderr, "missing or not visible") {
		t.Fatal(stderr)
	}
	for _, args := range [][]string{
		{"context", "--table", ""}, {"context", "--depth", "1"},
		{"context", "--table", "orders", "--depth", "-1"}, {"context", "--table", "orders", "--depth", "4"},
		{"tables", "--table", "orders"}, {"join", "orders", "customers", "--depth", "1"},
	} {
		_, stderr := run(t, "", 2, append([]string{"--demo", "--json"}, args...)...)
		if !json.Valid([]byte(stderr)) {
			t.Errorf("%v: %s", args, stderr)
		}
	}
}
