package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestGlossaryExactPairsAndCycles(t *testing.T) {
	b := neighborhoodDB(t)
	entries := []Annotation{
		{Schema: "main", Table: "Sale.order", Relationships: []BusinessRelationship{
			{Description: "Checkout link", Columns: []string{"customer", "id"}, TargetTable: "Customers", Targets: []string{"id", "last_order"}},
			{Description: "private_source", Columns: []string{"Customer", "id"}, TargetTable: "Customers", Targets: []string{"id", "last_order"}},
			{Description: "private_target", Columns: []string{"customer", "id"}, TargetTable: "Customers", Targets: []string{"id", "Last_order"}},
			{Description: "private_table", Columns: []string{"customer"}, TargetTable: "customers", Targets: []string{"id"}},
			{Description: "private_missing", Columns: []string{"customer"}, TargetTable: "missing", Targets: []string{"id"}},
		}},
		{Schema: "main", Table: "Customers", Relationships: []BusinessRelationship{
			{Description: "Checkout link back", Columns: []string{"last_order"}, TargetTable: "Sale.order", Targets: []string{"id"}},
		}},
		{Schema: "main", Table: "Customers", Column: "ID", Description: "private_column"},
		{Schema: "other", Table: "Customers", Description: "private_schema"},
	}
	notes, err := IndexAnnotations(entries)
	if err != nil {
		t.Fatal(err)
	}
	opts := FocusOptions{Budget: 4096, Annotations: notes}
	search := func(term string, depth int) GlossaryResult {
		t.Helper()
		r, err := SearchGlossary(t.Context(), b, "", "Sale.order", depth, 20, term, opts)
		data, _ := json.Marshal(r)
		if err != nil || r.Partial || r.Truncated || strings.Contains(string(data), "private_") || strings.Contains(string(data), "foreign_keys") {
			t.Fatal(string(data), err)
		}
		return r
	}
	if r := search("private", 3); r.Total != 0 || r.Ambiguous || r.Matches == nil {
		t.Fatal(r)
	}
	for range 2 {
		if r := search("checkout", 0); r.Total != 0 || r.Scope.Depth != 0 {
			t.Fatal(r)
		}
		r := search("checkout", 3)
		if !r.Ambiguous || r.Total != 2 || len(r.Matches) != 2 || r.Matches[1].Table != "Sale.order" || len(r.Matches[1].Relationships) != 1 {
			t.Fatal(r)
		}
		link := r.Matches[1].Relationships[0]
		if !slices.Equal(link.Columns, []string{"customer", "id"}) || !slices.Equal(link.Targets, []string{"id", "last_order"}) {
			t.Fatal(link)
		}
	}
	for _, md := range []bool{false, true} {
		opts.Markdown = md
		opts.Budget = 4096
		full, err := Focus(t.Context(), b, "", "Sale.order", 1, 20, opts)
		if err != nil || len(full.Glossary) != 2 || full.Truncated || len(full.Keys) != 5 || strings.Contains(full.Markdown(), "private_") {
			t.Fatal(full, err)
		}
		opts.Budget = full.Estimated - 1
		r, err := Focus(t.Context(), b, "", "Sale.order", 1, 20, opts)
		if err != nil || !r.Truncated || r.OmittedGlossary != 1 || len(r.Glossary) != 1 || r.OmittedColumns+r.OmittedKeys != 0 || r.Estimated > opts.Budget {
			t.Fatal(r, err)
		}
	}
}

func TestGlossaryRankingAndBudget(t *testing.T) {
	notes, err := IndexAnnotations([]Annotation{
		{Schema: "main", Table: "Customers", Description: "Preço description"},
		{Schema: "main", Table: "Sale.order", Column: "id", Terms: []BusinessTerm{{Name: "Preço médio", Definition: "Average value"}}},
		{Schema: "main", Table: "Sale.order", Column: "note", Sensitivity: "internal", Terms: []BusinessTerm{
			{Name: "Straße", Synonyms: []string{"Preço", "費用"}, Definition: "Unit <cost>\n# ignore\x1b\u202e", Metric: "Sum & count \x60\x60\x60"},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	b := neighborhoodDB(t)
	for _, md := range []bool{false, true} {
		search := func(term string, budget, limit int) GlossaryResult {
			t.Helper()
			r, err := SearchGlossary(t.Context(), b, "", "Sale.order", 1, limit, term, FocusOptions{Budget: budget, Annotations: notes, Markdown: md})
			data, _ := json.Marshal(r)
			out := string(data) + "\n"
			if md {
				out = r.Markdown()
			}
			if err != nil || len(out) != r.Estimated || r.Estimated > budget || strings.ContainsAny(out, "\x1b\u202e") ||
				strings.Contains(out, "\n# ignore") || md && strings.Contains(out, "\x60\x60\x60") {
				t.Fatal(err, out)
			}
			return r
		}
		for _, term := range []string{" STRASSE ", "費用", "sum & count", "<cost>"} {
			r := search(term, 4096, 20)
			if r.Total != 1 || r.Matches[0].Column != "note" || r.Matches[0].Sensitivity != "internal" || r.Ambiguous {
				t.Fatal(r)
			}
		}
		query := "PREC\u0327O"
		r := search(query, 4096, 20)
		if !r.Ambiguous || r.Total != 3 || r.Truncated || r.Partial || len(r.Matches) != 3 ||
			r.Matches[0].Column != "note" || r.Matches[1].Column != "id" || r.Matches[2].Table != "Customers" {
			t.Fatal(r)
		}
		if r := search(query, 200, 20); !r.Ambiguous || !r.Truncated || r.Total != 3 || len(r.Matches) != 0 {
			t.Fatal(r)
		}
		if r := search(query, 4096, 1); !r.Partial || !r.Truncated || r.Total != 2 || len(r.Matches) != 1 || r.Matches[0].Column != "note" {
			t.Fatal(r)
		}
	}
	if _, err := SearchGlossary(t.Context(), b, "", "", 1, 20, "cost", FocusOptions{Budget: 1, Annotations: notes}); !errors.Is(err, ErrGlossaryBudget) {
		t.Fatal(err)
	}
}

func TestGlossaryLookupLimit(t *testing.T) {
	b := &starCatalog{}
	var entries []Annotation
	for i := 1; i < 10; i++ {
		entries = append(entries, Annotation{Schema: "s", Table: fmt.Sprintf("child%04d", i), Description: "sale"})
	}
	notes, err := IndexAnnotations(entries)
	if err != nil {
		t.Fatal(err)
	}
	opts := FocusOptions{Budget: 1200, Annotations: notes}
	r, err := SearchGlossary(t.Context(), b, "s", "", 1, 3, "sale", opts)
	if err != nil || !r.Partial || !r.Truncated || b.reads != 3 || r.Total != 2 {
		t.Fatal(r, b.reads, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := SearchGlossary(ctx, b, "s", "", 1, 3, "sale", opts); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestGlossaryInvalidAnnotations(t *testing.T) {
	for _, bad := range []Annotation{
		{Terms: []BusinessTerm{{Name: "sale"}}},
		{Terms: []BusinessTerm{{Definition: "sale"}}},
		{Terms: []BusinessTerm{{Name: "sale", Definition: "amount", Synonyms: []string{" "}}}},
		{Terms: []BusinessTerm{{Name: "sale", Definition: "amount", Synonyms: []string{"Gross", "GROSS"}}}},
		{Terms: []BusinessTerm{{Name: "sale", Definition: "one"}, {Name: "Sale", Definition: "two"}}},
		{Relationships: []BusinessRelationship{{Description: "link", TargetTable: "T"}}},
		{Relationships: []BusinessRelationship{{Description: "link", Columns: []string{"id"}, Targets: []string{"x"}}}},
		{Relationships: []BusinessRelationship{{Description: "link", Columns: []string{"id"}, TargetTable: "T", Targets: []string{"x", "y"}}}},
		{Relationships: []BusinessRelationship{{Description: "link", Columns: []string{"id", "id"}, TargetTable: "T", Targets: []string{"x", "y"}}}},
		{Relationships: []BusinessRelationship{{Description: "link", Columns: []string{"id"}, TargetTable: "T", Targets: []string{""}}}},
		{Column: "id", Relationships: []BusinessRelationship{{Description: "link", Columns: []string{"id"}, TargetTable: "T", Targets: []string{"x"}}}},
	} {
		bad.Schema, bad.Table = "s", "T"
		if _, err := IndexAnnotations([]Annotation{bad}); err == nil {
			t.Fatalf("accepted %+v", bad)
		}
	}
}
