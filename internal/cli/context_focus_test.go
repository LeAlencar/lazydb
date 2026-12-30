package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lealencar/lazydb/internal/catalog"
)

func TestFocusCLIHelp(t *testing.T) {
	isolatedCLI(t)
	help, _ := run(t, "", 0, "--help")
	for _, flag := range []string{"--budget", "--annotations", "markdown"} {
		if !strings.Contains(help, flag) {
			t.Errorf("missing %q", flag)
		}
	}
	form := readCommandHelp(t, "context").Forms[0]
	if len(form.Flags["budget"].Requires) != 0 || *form.Flags["budget"].Minimum != 1 ||
		!slices.Equal(form.Flags["glossary"].Requires, []string{"annotations", "budget"}) ||
		!slices.Equal(form.Flags["annotations"].Requires, []string{"budget"}) ||
		!slices.Contains(form.Flags["format"].Enum, "markdown") {
		t.Fatal("missing context options in help")
	}
	legacy, _ := run(t, "", 0, "--demo", "context", "--table", "orders", "--json")
	checkHelpSchema(t, form.Result, legacy, true)
	if strings.Contains(legacy, "budget") || !strings.Contains(legacy, "primary_key") {
		t.Fatal(legacy)
	}
	compact, _ := run(t, "", 0, "--demo", "context", "--table", "orders", "--budget", "600")
	checkHelpSchema(t, form.Result, compact, true)
	var r catalog.Focused
	if json.Unmarshal([]byte(compact), &r) != nil || len(compact) != r.Estimated || len(compact) > 600 || !r.Truncated ||
		r.Partial || r.OmittedColumns < 1 || len(r.Keys) != 1 || len(r.Tables) != 2 {
		t.Fatal(compact)
	}
}

func TestFocusCLIAnnotations(t *testing.T) {
	isolatedCLI(t)
	path := filepath.Join(t.TempDir(), "notes.json")
	entries := []catalog.Annotation{
		{Schema: "main", Table: "orders", Description: "Réservations ```\r\n# bad\x1b[2J\u202e[link](https://invalid.example)"},
		{Schema: "main", Table: "orders", Column: "status", Sensitivity: "restricted\u009b\u2028private"},
		{Schema: "main", Table: "orders", Column: "Status", Sensitivity: "private_value"},
		{Schema: "other", Table: "orders", Description: "private_value"},
		{Schema: "main", Table: "customers", Description: "private_value"},
	}
	data, _ := json.Marshal(entries)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	args := []string{"--demo", "context", "main", "--table", "orders", "--depth", "0", "--budget", "1200", "--annotations", path}
	raw, _ := run(t, "", 0, append(args, "--json")...)
	checkHelpSchema(t, readCommandHelp(t, "context").Forms[0].Result, raw, true)
	var r catalog.Focused
	if json.Unmarshal([]byte(raw), &r) != nil || r.Estimated != len(raw) || r.Truncated ||
		r.OmittedDescriptions != 0 || len(r.Tables) != 1 || !strings.Contains(r.Tables[0].Description, "Réservations") ||
		!strings.Contains(raw, "restricted") || strings.Contains(raw, "private_value") || strings.ContainsAny(raw, "\x1b\u009b\u2028\u202e") {
		t.Fatal(raw)
	}
	out, _ := run(t, "", 0, append(args, "--format", "markdown")...)
	for _, want := range []string{"# Schema", "Réservations", `\u0060\u0060\u0060`, "restricted", fmt.Sprintf("estimated tokens %d / 1200", len(out))} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q: %s", want, out)
		}
	}
	for _, bad := range []string{"private_value", "\n# bad", "\x1b", "\u009b", "\u2028", "\u202e", "```", "customers"} {
		if strings.Contains(out, bad) {
			t.Errorf("unexpected %q: %s", bad, out)
		}
	}
}

func TestFocusCLIErrors(t *testing.T) {
	isolatedCLI(t)
	for _, args := range [][]string{
		{"context", "--budget", "500"}, {"context", "--table", "orders", "--budget", "0"}, {"context", "--table", "orders", "--budget", "-1"},
		{"context", "--table", "orders", "--budget", "500", "--format", "table"}, {"context", "--table", "orders", "--format", "markdown"},
		{"context", "--table", "orders", "--annotations", "a.json"}, {"context", "--table", "orders", "--budget", "500", "--annotations", "-"},
		{"context", "--table", "orders", "--budget", "500", "--budget", "600"}, {"query", "SELECT 1", "--budget", "500", "--annotations", "a.json"},
		{"mcp", "--annotations", "private_value"}, {"tables", "--format", "markdown"},
	} {
		run(t, "", 2, append([]string{"--demo"}, args...)...)
	}
	args := []string{"--demo", "context", "--table", "orders", "--json", "--budget"}
	_, stderr := run(t, "", 1, append(args, "1")...)
	if !strings.Contains(stderr, "increase") || !strings.Contains(stderr, "invalid_input") {
		t.Fatal(stderr)
	}
	path := filepath.Join(t.TempDir(), "private_value.json")
	const entry = `{"schema":"main","table":"orders","description":"private_value"}`
	for _, bad := range []string{"null", "[] trailing", "[{}]", "[" + entry + "," + entry + "]", `[{"schema":"main","table":"orders","unknown":"private_value"}]`, strings.Repeat(" ", 1<<20+1)} {
		if err := os.WriteFile(path, []byte(bad), 0600); err != nil {
			t.Fatal(err)
		}
		_, stderr := run(t, "", 2, append(args, "1200", "--annotations", path)...)
		if strings.Contains(stderr, "private_value") || !strings.Contains(stderr, "invalid_input") {
			t.Fatal(stderr)
		}
	}
}
