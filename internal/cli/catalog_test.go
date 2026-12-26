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
	if err := p.catalog(t.Context(), b, "context", nil, 2); err != nil {
		t.Fatal(err)
	}
	var snap catalogSnapshot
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
	if err := p.catalog(t.Context(), b, "context", []string{"main"}, 2); err != nil || !strings.Contains(out.String(), "main.orders") || !strings.Contains(out.String(), "truncated") {
		t.Fatal(out.String(), err)
	}
	out.Reset()
	if err := p.catalog(t.Context(), b, "join", []string{"customers", "orders"}, 200); err != nil || !strings.Contains(out.String(), `JOIN "main"."orders" t1`) || !strings.Contains(out.String(), `t0."customer_id" = t1."customer_id"`) {
		t.Fatal(out.String(), err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	out.Reset()
	if err := p.catalog(ctx, b, "context", nil, 2); err == nil || out.Len() > 0 {
		t.Fatal("canceled snapshot must not produce partial results")
	}
}

func TestJoinNameParser(t *testing.T) {
	for _, tc := range []struct {
		args     []string
		from, to catalogName
	}{
		{[]string{"Customers", "orders"}, catalogName{"main", "Customers"}, catalogName{"main", "orders"}},
		{[]string{"sales.Items", "public.v.whole"}, catalogName{"sales", "Items"}, catalogName{"public", "v.whole"}},
		{[]string{"Sales.Q", "O.Line", "p.ID"}, catalogName{"Sales.Q", "O.Line"}, catalogName{"Sales.Q", "p.ID"}},
	} {
		from, to, err := joinNames("main", tc.args)
		if err != nil || from != tc.from || to != tc.to {
			t.Errorf("%v got %v → %v, %v", tc.args, from, to, err)
		}
	}
	for _, args := range [][]string{nil, {"t"}, {".t", "v"}, {"t", "schema."}, {"t", ""}, {"", "t", "v"}} {
		if _, _, err := joinNames("main", args); err == nil {
			t.Errorf("accepted %v", args)
		}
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
	if err := p.catalog(t.Context(), b, "join", []string{"main", `Sto"re`, "lines"}, 200); err != nil {
		t.Fatal(err)
	}
	var got joinResult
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
	sale, refund := catalogName{"main", "Sale.order"}, catalogName{"main", "refund"}
	paths, err := discoverJoins(t.Context(), b, sale, refund)
	if err != nil || !paths.Ambiguous || len(paths.Paths) != 2 || paths.Paths[0].SQL == paths.Paths[1].SQL {
		t.Fatal(paths, err)
	}
	for name, want := range map[string]string{"standalone": "no foreign key path", "missing": "missing or not visible"} {
		if _, err := discoverJoins(t.Context(), b, sale, catalogName{"main", name}); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatal(err)
		}
	}
}

func TestShortestJoinPaths(t *testing.T) {
	a, b, c, d := catalogName{"s", "a"}, catalogName{"s", "b"}, catalogName{"s", "c"}, catalogName{"s", "d"}
	g := joinGraph{}
	link := func(x, y catalogName) {
		g[x] = append(g[x], joinStep{From: x, To: y})
		g[y] = append(g[y], joinStep{From: y, To: x})
	}
	link(a, b)
	link(a, c)
	link(b, c)
	link(c, d)
	link(b, d)
	paths, truncated := g.shortest(a, d)
	if truncated || len(paths) != 2 || len(paths[0]) != 2 || len(paths[1]) != 2 || paths[0][0].To == paths[1][0].To {
		t.Fatal(paths)
	}
	if paths, _ := g.shortest(a, a); len(paths) != 0 {
		t.Fatal("cycle passed for self reference")
	}
	g[a] = append(g[a], joinStep{From: a, To: a})
	if paths, _ := g.shortest(a, a); len(paths) != 1 || len(paths[0]) != 1 {
		t.Fatal(paths)
	}
	for range 10 {
		link(a, d)
	}
	if paths, truncated := g.shortest(a, d); len(paths) != 8 || !truncated || len(paths[0]) != 1 {
		t.Fatal(paths, truncated)
	}
}

func TestJoinQuoting(t *testing.T) {
	s := joinStep{From: catalogName{"schema", `"A`}, To: catalogName{"other", "b"}, Columns: []string{"x]y"}, Targets: []string{"i`d"}}
	for driver, want := range map[string]string{
		"oracle": `"schema"."""A"`, "postgres": `"schema"."""A"`, "sqlite": `"schema"."""A"`,
		"mysql": "t1.`i``d`", "mariadb": "t1.`i``d`", "sqlserver": "t0.[x]]y]",
	} {
		if got := joinSQL(driver, []joinStep{s}); !strings.Contains(got, want) {
			t.Errorf("%s: %s", driver, got)
		}
	}
}
