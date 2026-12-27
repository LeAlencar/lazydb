package catalog

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/lealencar/lazydb/internal/db"
)

func TestRelationshipGraphSQLite(t *testing.T) {
	b := neighborhoodDB(t)
	tables, err := b.ListTables(t.Context(), "main")
	if err != nil {
		t.Fatal(err)
	}
	load := func(name string) RelationshipGraph {
		t.Helper()
		g, err := Relationships(t.Context(), b, Name{"main", name}, map[string][]db.TableInfo{"main": tables})
		if err != nil {
			t.Fatal(err)
		}
		return g
	}
	root := Name{"main", "Sale.order"}
	g := load(root.Table)
	if g.Partial || g.Truncated || len(g.Links) != 4 || len(g.Links[root]) != 5 {
		t.Fatalf("unexpected neighborhood: %+v", g)
	}
	var items, self, cycle int
	for _, e := range g.Links[root] {
		switch e.To.Table {
		case "items":
			items++
			if e.Cycle || !e.Reverse || e.Columns[0] != "id" || !slices.Contains([]string{"sale", "replacement"}, e.Targets[0]) {
				t.Fatal(e)
			}
		case "Customers":
			cycle++
			if !e.Cycle {
				t.Fatal(e)
			}
		case "Sale.order":
			self++
			if e.Reverse || e.Cycle || e.Columns[0] != "parent" {
				t.Fatal(e)
			}
		}
	}
	if items != 2 || self != 1 || cycle != 2 {
		t.Fatalf("incoming alternatives, self or cycle missing: %+v", g.Links[root])
	}
	if g := load("report"); g.Partial || len(g.Links) != 1 || len(g.Links[Name{"main", "report"}]) != 0 {
		t.Fatal("disconnected view", g)
	}
	if g := load("broken"); !g.Partial || len(g.Links) != 1 || len(g.Links[Name{"main", "broken"}]) != 0 {
		t.Fatal("invisible target exposed or silently skipped", g)
	}
}

// All row, SQL and catalog-wide methods panic if invoked. This backend only
// exposes outgoing metadata, so the graph must also flag partial discovery.
type mapCatalog struct {
	db.Backend
	keys  map[Name][]db.ForeignKey
	reads []Name
}

func (b *mapCatalog) Driver() string { return "test" }
func (b *mapCatalog) ListForeignKeys(_ context.Context, schema, table string) ([]db.ForeignKey, error) {
	n := Name{schema, table}
	b.reads = append(b.reads, n)
	return b.keys[n], nil
}

func mapKey(key string, to Name) db.ForeignKey {
	return db.ForeignKey{Name: key, Schema: to.Schema, Table: to.Table, Columns: []string{"tenant", "buyer"}, References: []string{"org", "id"}}
}

func TestRelationshipGraphMetadataOnly(t *testing.T) {
	a, b, c, d := Name{"s", "a"}, Name{"s", "buyers"}, Name{"other", "buyers"}, Name{"s", "d"}
	far := Name{"s", "far"}
	broken := mapKey("incomplete", d)
	broken.References = []string{"org"}
	pool := &mapCatalog{keys: map[Name][]db.ForeignKey{
		a: {mapKey("primary", b), mapKey("backup", c)},
		b: {mapKey("address", d)},
		c: {mapKey("address", d), broken},
		d: {mapKey("too_far", far)},
	}}
	tables := map[string][]db.TableInfo{
		"s":     {{Name: "a"}, {Name: "buyers"}, {Name: "d"}, {Name: "far"}, {Name: "unrelated"}},
		"other": {{Name: "buyers"}},
	}
	g, err := Relationships(t.Context(), pool, a, tables)
	if err != nil || !g.Partial || g.Truncated || !slices.Equal(pool.reads, []Name{a, b, c, d}) {
		t.Fatalf("reads %v, graph %+v, err %v", pool.reads, g, err)
	}
	if len(g.Links) != 4 || len(g.Links[d]) != 3 || g.Links[d][0].To != b || g.Links[d][1].To != c || !g.Links[d][2].Incomplete {
		t.Fatalf("lost alternate path or expanded past depth %d: %+v", RelationshipDepth, g.Links)
	}
	e := g.Links[d][0]
	if !e.Reverse || e.Cycle || !slices.Equal(e.Columns, []string{"org", "id"}) || !slices.Equal(e.Targets, []string{"tenant", "buyer"}) {
		t.Fatalf("reversed composite key: %+v", e)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Relationships(ctx, pool, a, tables); !errors.Is(err, context.Canceled) || len(pool.reads) != 4 {
		t.Fatal("cancelled discovery performed work", err)
	}
	if _, err := Relationships(t.Context(), pool, Name{"missing", "buyers"}, tables); err == nil || len(pool.reads) != 4 {
		t.Fatal("read metadata outside Explorer")
	}
}

func TestRelationshipGraphBudgets(t *testing.T) {
	root := Name{"s", "root"}
	for _, parallel := range []bool{true, false} {
		pool := &mapCatalog{keys: make(map[Name][]db.ForeignKey)}
		tables := map[string][]db.TableInfo{"s": {{Name: root.Table}}}
		for i := 0; i <= maxMapKeys; i++ {
			name := fmt.Sprint(i)
			dest := name
			if parallel {
				dest = "same"
			}
			tables["s"] = append(tables["s"], db.TableInfo{Name: dest})
			pool.keys[root] = append(pool.keys[root], mapKey(name, Name{"s", dest}))
		}
		g, err := Relationships(t.Context(), pool, root, tables)
		want := maxMapTables - 1
		if parallel {
			want = maxMapKeys
		}
		if err != nil || !g.Truncated || len(g.Links[root]) != want || len(g.Links) > maxMapTables || len(pool.reads) > maxMapTables {
			t.Fatalf("map exceeded budget or lost keys: %d links, %d tables, %d reads, limited %v, %v", len(g.Links[root]), len(g.Links), len(pool.reads), g.Truncated, err)
		}
	}
}
