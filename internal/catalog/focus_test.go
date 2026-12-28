package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/lealencar/lazydb/internal/db"
)

func TestFocusCyclesAndCoverage(t *testing.T) {
	pool := neighborhoodDB(t)
	for _, tc := range []struct {
		root                              string
		depth, limit, total, tables, keys int
		partial, truncated                bool
	}{
		{"Sale.order", 0, 20, 1, 1, 1, false, false},
		{"Sale.order", 1, 2, 3, 2, 3, false, true},
		{"Sale.order", 2, 1, 3, 1, 1, true, true},
		{"Sale.order", 2, 20, 4, 4, 6, false, false},
		{"broken", 1, 20, 1, 1, 0, true, false},
		{"report", 1, 20, 1, 1, 0, false, false},
	} {
		r, err := Focus(t.Context(), pool, "", tc.root, tc.depth, tc.limit, FocusOptions{Budget: 4096})
		if err != nil || len(r.Tables) != tc.tables || len(r.Keys) != tc.keys || r.Total != tc.total ||
			r.Partial != tc.partial || r.Truncated != tc.truncated || r.Tables[0].Table != tc.root ||
			r.Tables[0].View != (tc.root == "report") {
			t.Fatalf("%+v: %+v, %v", tc, r, err)
		}
		data, _ := json.Marshal(r)
		for _, forbidden := range []string{"private_", "unavailable", "sale.ORDER"} {
			if strings.Contains(string(data), forbidden) {
				t.Fatalf("unexpected value %s", data)
			}
		}
		if tc.tables == 4 {
			var incoming []string
			for _, k := range r.Keys {
				if k.From == "items" && k.To == "Sale.order" {
					incoming = append(incoming, k.Columns[0])
				}
			}
			slices.Sort(incoming)
			if !slices.Equal(incoming, []string{"replacement", "sale"}) {
				t.Fatalf("lost parallel paths or reversed direction: %+v", r.Keys)
			}
		}
	}
	for _, root := range []string{"", "sale.order", "missing"} {
		if _, err := Focus(t.Context(), pool, "", root, 1, 10, FocusOptions{Budget: 500}); err == nil {
			t.Fatalf("unexpected root %q", root)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Focus(ctx, pool, "", "items", 1, 10, FocusOptions{Budget: 500}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestFocusCompositeBudgetBoundaries(t *testing.T) {
	s := Snapshot{Driver: "sqlite", Schema: "s", Scope: &Scope{"注文", 1}, Total: 2, Tables: []Table{
		{Name: Name{"s", "注文"}, Columns: []Column{
			{Name: "note"}, {Name: "地域", Primary: true}, {Name: "ID", Primary: true},
		}},
		{Name: Name{"s", "Línes"}, Columns: []Column{
			{Name: "sku", Primary: true}, {Name: "seq", Primary: true}, {Name: "地域"}, {Name: "order_id"},
		}, Keys: []db.ForeignKey{
			{Name: "pair", Schema: "s", Table: "注文", Columns: []string{"ORDER_id", "地域"}, References: []string{"id", "地域"}},
		}},
	}}
	notes, err := IndexAnnotations([]Annotation{
		{Schema: "s", Table: "注文", Description: "見積もり & <coût>"},
		{Schema: "s", Table: "Línes", Column: "order_id", Sensitivity: "PII", Description: "purchaser"},
		{Schema: "s", Table: "Línes", Column: "Order_ID", Description: "hidden"},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, markdown := range []bool{false, true} {
		var small, root, key, full bool
		for budget := 1; budget <= 1100; budget += 7 {
			r, err := fit(t.Context(), s, FocusOptions{Budget: budget, Annotations: notes, Markdown: markdown})
			if errors.Is(err, ErrBudget) {
				small = true
				if root {
					t.Fatal("lost root with larger budget")
				}
				continue
			}
			data, _ := json.Marshal(r)
			out := string(data) + "\n"
			if markdown {
				out = r.Markdown()
			}
			if err != nil || r.Estimated != len(out) || r.Estimated > budget || !utf8.ValidString(out) || strings.Contains(out, "hidden") ||
				len(r.Tables) == 0 || len(r.Tables[0].Columns) < 2 || r.Tables[0].Columns[0].Name != "地域" || r.Tables[0].Columns[1].Name != "ID" {
				t.Fatalf("%d: %s %v", budget, out, err)
			}
			columns := 0
			for _, tbl := range r.Tables {
				columns += len(tbl.Columns)
			}
			if columns+r.OmittedColumns != 7 || len(r.Keys)+r.OmittedKeys != 1 || r.Partial {
				t.Fatalf("bad counts: %s", out)
			}
			if len(r.Keys) == 0 {
				root = true
				if len(r.Tables) != 1 || !r.Truncated || columns != 2 {
					t.Fatalf("incomplete edge or wrong priorities: %s", out)
				}
				continue
			}
			key = true
			k := r.Keys[0]
			if k.From != "Línes" || k.To != "注文" || !slices.Equal(k.Columns, []string{"order_id", "地域"}) ||
				!slices.Equal(k.Targets, []string{"ID", "地域"}) || len(r.Tables) != 2 || len(r.Tables[1].Columns) != 4 ||
				r.Tables[1].Columns[2].Sensitivity != "PII" {
				t.Fatalf("split or reversed composite FK: %s", out)
			}
			if !r.Truncated {
				full = true
				if columns != 7 || r.OmittedDescriptions != 0 || r.Tables[1].Columns[2].Description != "purchaser" {
					t.Fatal(out)
				}
			}
		}
		if !small || !root || !key || !full {
			t.Fatalf("missing budget boundary: %v %v %v %v", small, root, key, full)
		}
	}
	s.Tables[1].Keys[0].References = []string{"ID"}
	if r, err := fit(t.Context(), s, FocusOptions{Budget: 2048}); err != nil || !r.Partial || len(r.Keys) > 0 || len(r.Tables) != 1 {
		t.Fatalf("incomplete metadata: %+v %v", r, err)
	}
}

// Other backend methods panic. The fixture has one incoming edge per
// child, in either driver order, and no application rows.
type starCatalog struct {
	db.Backend
	reverse bool
	reads   int
}

func (*starCatalog) Driver() string { return "fixture" }
func (*starCatalog) ListTables(context.Context, string) ([]db.TableInfo, error) {
	tables := []db.TableInfo{{Schema: "s", Name: "Root"}}
	for i := 1; i < 10000; i++ {
		tables = append(tables, db.TableInfo{Schema: "s", Name: fmt.Sprintf("child%04d", i)})
	}
	return tables, nil
}
func (b *starCatalog) DescribeTable(context.Context, string, string) ([]db.ColumnInfo, error) {
	b.reads++
	return []db.ColumnInfo{{Name: "id", IsPrimary: true}, {Name: "parent"}}, nil
}
func (*starCatalog) ListForeignKeys(_ context.Context, _, table string) ([]db.ForeignKey, error) {
	if table == "Root" {
		return nil, nil
	}
	return []db.ForeignKey{{Name: "fk", Columns: []string{"parent"}, Schema: "s", Table: "Root", References: []string{"id"}}}, nil
}
func (b *starCatalog) Incoming(_ context.Context, _, table string) ([]db.ForeignKey, error) {
	if table != "Root" {
		return nil, nil
	}
	var keys []db.ForeignKey
	for i := 1; i < 10000; i++ {
		keys = append(keys, db.ForeignKey{Name: "fk", Schema: "s", Table: fmt.Sprintf("child%04d", i), Columns: []string{"id"}, References: []string{"parent"}})
	}
	if b.reverse {
		slices.Reverse(keys)
	}
	return keys, nil
}
func TestFocusTenThousandObjects(t *testing.T) {
	for _, limit := range []int{3, 10000} {
		var first Focused
		for _, reverse := range []bool{false, true} {
			b := &starCatalog{reverse: reverse}
			r, err := Focus(t.Context(), b, "s", "Root", 1, limit, FocusOptions{Budget: 1024})
			if err != nil || b.reads != limit || r.Total != 10000 || !r.Truncated || r.Partial ||
				len(r.Tables) < 2 || r.Tables[1].Table != "child0001" || r.Estimated > 1024 ||
				len(r.Keys)+r.OmittedKeys != limit-1 || len(r.Keys) != len(r.Tables)-1 {
				t.Fatalf("limit %d, %d metadata reads: %+v %v", limit, b.reads, r, err)
			}
			if reverse && !reflect.DeepEqual(first, r) {
				t.Fatal("driver order changed the selected neighborhood")
			}
			first = r
		}
	}
}

func TestFocusSizeAcrossPowerOfTen(t *testing.T) {
	for _, markdown := range []bool{false, true} {
		r := Focused{Schema: "s", Scope: Scope{Table: "T"}, Budget: 1500}
		r.measure(markdown)
		r.Schema += strings.Repeat("x", 1000-r.Estimated)
		r.measure(markdown)
		data, _ := json.Marshal(r)
		size := len(data) + 1
		if markdown {
			size = len(r.Markdown())
		}
		if size != 1001 || r.Estimated != size {
			t.Fatalf("estimate %d, actual %d", r.Estimated, size)
		}
	}
}
