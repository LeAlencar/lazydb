package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lealencar/lazydb/internal/catalog"
)

func TestGlossaryCLI(t *testing.T) {
	isolatedCLI(t)
	path := filepath.Join("..", "..", "docs", "glossary.example.json")
	form := readCommandHelp(t, "context").Forms[0]
	base := []string{"--demo", "context", "main", "--annotations", path, "--budget", "2000"}
	search := func(term string, flags ...string) catalog.GlossaryResult {
		t.Helper()
		raw, _ := run(t, "", 0, append(append(base, "--glossary", term, "--json"), flags...)...)
		checkHelpSchema(t, form.Result, raw, true)
		var r catalog.GlossaryResult
		if json.Unmarshal([]byte(raw), &r) != nil || len(raw) != r.Estimated || r.Budget != 2000 || r.Truncated || r.Partial ||
			strings.Contains(raw, "São Paulo") || strings.Contains(raw, "foreign_keys") {
			t.Fatal(raw)
		}
		return r
	}
	if r := search("gmv"); r.Total != 1 || r.Matches[0].Table != "orders" || r.Matches[0].Column != "total" ||
		r.Matches[0].Sensitivity != "internal" || r.Matches[0].Terms[0].Metric == "" {
		t.Fatal(r)
	}
	if r := search("buyer"); r.Total != 2 || !r.Ambiguous {
		t.Fatal(r)
	}
	if r := search("buyer", "--table", "orders", "--depth", "0"); r.Total != 1 || r.Ambiguous || r.Matches[0].Column != "customer_id" {
		t.Fatal(r)
	}
	if r := search("work queue"); r.Total != 1 || len(r.Matches[0].Relationships) != 1 || r.Matches[0].Relationships[0].TargetTable != "pending_orders" {
		t.Fatal(r)
	}
	// The business link to the view must not change the declared key graph.
	if r := search("work queue", "--table", "orders", "--depth", "3"); r.Total != 0 {
		t.Fatal(r)
	}
	focus, _ := run(t, "", 0, append(base, "--table", "orders", "--json")...)
	checkHelpSchema(t, form.Result, focus, true)
	if !strings.Contains(focus, "GMV") || !strings.Contains(focus, "One order per checkout") || strings.Contains(focus, "pending_orders") {
		t.Fatal(focus)
	}
	md, _ := run(t, "", 0, append(base, "--glossary", "checkout", "--format", "markdown")...)
	if !strings.Contains(md, "Business relationship") || !strings.Contains(md, "pending_orders") ||
		!strings.Contains(md, fmt.Sprintf("estimated tokens %d / 2000", len(md))) {
		t.Fatal(md)
	}
}

func TestGlossaryCLIValidation(t *testing.T) {
	isolatedCLI(t)
	path := filepath.Join(t.TempDir(), "private_value.json")
	if err := os.WriteFile(path, []byte(`[{"schema":"main","table":"orders","terms":[{"name":"private_value","definition":"x","sql":"private_value"}]}]`), 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"context", "--glossary", "private_value", "--budget", "500"},
		{"context", "--glossary", "private_value", "--annotations", path},
		{"context", "--glossary", "private_value", "--annotations", path, "--budget", "500"},
		{"context", "--glossary", "private_value", "--glossary", "x", "--budget", "500", "--annotations", path},
		{"query", "--glossary", "private_value"},
	} {
		_, stderr := run(t, "", 2, append(args, "--json")...)
		if strings.Contains(stderr, "private_value") || !strings.Contains(stderr, "invalid_input") {
			t.Fatal(stderr)
		}
	}
	if err := os.WriteFile(path, []byte("[]"), 0600); err != nil {
		t.Fatal(err)
	}
	base := []string{"--demo", "context", "--json", "--annotations", path, "--budget", "500", "--glossary"}
	for _, term := range []string{"", "  ", strings.Repeat("費", 257)} {
		run(t, "", 2, append(base, term)...)
	}
	run(t, "", 2, append(base, "x", "--format", "table")...)
	run(t, "", 2, append(base, "x", "--depth", "1")...)
	_, stderr := run(t, "", 1, append(base, "private_value", "--table", "private_value")...)
	if strings.Contains(stderr, "private_value") {
		t.Fatal(stderr)
	}
}
