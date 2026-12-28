package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lealencar/lazydb/internal/audit"
	"github.com/lealencar/lazydb/internal/export"
)

// Reuse the isolated, bound report fixture on every engine in the matrix.
func checkBoundMaskSuggestions(t *testing.T, statement string, args []string) {
	t.Helper()
	saveReportSQL(t, "sales", strings.Replace(statement, "AS label_a", "AS customer_email", 1))
	out, _ := run(t, "", 0, append([]string{"--conn", "client", "report", "preview", "--suggest-masks"}, args...)...)
	if strings.TrimSpace(out) != `{"masked_columns":[],"suggestions":[{"index":0,"reason":"email"}]}` {
		t.Fatal("unexpected bound mask review")
	}
}

func TestMaskSuggestionsOffline(t *testing.T) {
	isolatedCLI(t)
	t.Chdir(t.TempDir())
	const input = `{"columns":["id","CPF","CPF","phone","nota [pii]","email_verified"],"rows":[["7","private-1","private-2",null,"private-3","ok"]]}`
	const expected = `{"masked_columns":[],"suggestions":[{"index":1,"reason":"cpf"},{"index":2,"reason":"cpf"},{"index":3,"reason":"phone"},{"index":4,"reason":"annotation"}]}`
	for _, data := range []string{input, `{"columns":["id","CPF","CPF","phone","nota [pii]","email_verified"],"rows":[]}`} {
		out, _ := run(t, data, 0, "render", "--suggest-masks", "--json")
		if strings.TrimSpace(out) != expected {
			t.Fatal("review changed with row content or included private data")
		}
		checkHelpSchema(t, readCommandHelp(t, "render").Forms[0].Result, out, true)
	}
	out, _ := run(t, input, 0, "render", "--suggest-masks", "--mask", "cpf", "--format", "table")
	for _, want := range []string{"Already selected", "phone", "annotation", "2 suggested", "--mask-suggested"} {
		if !strings.Contains(out, want) || strings.Contains(out, "private") {
			t.Fatalf("unsafe or missing human review field %s", want)
		}
	}
	out, _ = run(t, input, 0, "render", "--mask", "cpf", "--json")
	if !strings.Contains(out, `["7","[REDACTED]","[REDACTED]",null,"private-3","ok"]`) {
		t.Fatal("partial acceptance masked the wrong fields")
	}
	out, _ = run(t, input, 0, "render", "--mask-suggested", "--json")
	if !strings.Contains(out, `["7","[REDACTED]","[REDACTED]",null,"[REDACTED]","ok"]`) {
		t.Fatal("masked display lost NULL or unselected field")
	}
	out, _ = run(t, input, 0, "render", "--mask-suggested", "--csv", "out.csv", "--html", "out.html", "--json")
	checkSuggestedFiles(t, out, []int{1, 2, 3, 4}, 3)
	out, _ = run(t, "email_verified,microphone\n", 0, "render", "--input", "csv", "--suggest-masks")
	if strings.TrimSpace(out) != `{"masked_columns":[],"suggestions":[]}` {
		t.Fatal("misleading headers must return empty arrays")
	}
}

func checkSuggestedFiles(t *testing.T, out string, positions []int, replacements int) {
	t.Helper()
	var summary export.Summary
	if err := json.Unmarshal([]byte(out), &summary); err != nil || summary.Metadata == nil ||
		!slices.Equal(summary.Metadata.MaskedColumns, positions) || strings.Contains(out, "private") || len(summary.Files) == 0 {
		t.Fatal("incorrect receipt", err)
	}
	for _, path := range summary.Files {
		data, err := os.ReadFile(path)
		if err != nil || strings.Contains(string(data), "private") || strings.Count(string(data), "[REDACTED]") != replacements {
			t.Fatal("wrong masks in file", err)
		}
	}
}

func TestMaskSuggestionsPresetAndProfile(t *testing.T) {
	reportMaskProfiles(t)
	t.Chdir(t.TempDir())
	const sql = `SELECT 'private-a' AS email, {{note:text}} AS label, 'private-b' AS eMail, 'private-c' AS celular, NULL AS CPF, 'private-d' AS extra`
	dir := saveReportSQL(t, "orders", sql)
	savePreset(t, dir, "weekly", reviewPreset)
	args := []string{"--conn", "reader", "--preset", "weekly", "--param", "note=private-e", "--mask", "extra", "--json", "report"}
	for _, action := range []string{"preview", "run"} {
		out, _ := run(t, "", 0, append(args, action, "--suggest-masks")...)
		if strings.TrimSpace(out) != `{"masked_columns":[0,1,2,5],"suggestions":[{"index":3,"reason":"phone"},{"index":4,"reason":"cpf"}]}` {
			t.Fatal("required and optional masks mixed")
		}
		checkHelpSchema(t, readCommandHelp(t, "report "+action).Forms[0].Result, out, true)
	}
	out, _ := run(t, "", 0, append(args, "preview")...)
	if !strings.Contains(out, `["[REDACTED]","[REDACTED]","[REDACTED]","private-c",null,"[REDACTED]"]`) {
		t.Fatal("review changed masks without opt-in")
	}
	out, _ = run(t, "", 0, append(args, "preview", "--mask-suggested")...)
	if !strings.Contains(out, `["[REDACTED]","[REDACTED]","[REDACTED]","[REDACTED]",null,"[REDACTED]"]`) {
		t.Fatal("preview did not combine masks")
	}
	out, _ = run(t, "", 0, append(args, "run", "--mask-suggested", "--output-dir", ".")...)
	checkSuggestedFiles(t, out, []int{0, 1, 2, 3, 4, 5}, 5)
	// Matching remains mandatory, even for an empty result.
	for _, missing := range []string{"AS email", "AS label"} {
		statement := strings.Replace(sql, missing, "AS absent", 1)
		statement = strings.Replace(statement, "AS eMail", "AS another", 1)
		saveReportSQL(t, "orders", statement+" WHERE 0")
		for _, flags := range [][]string{{"preview", "--suggest-masks"}, {"preview", "--mask-suggested"}, {"run", "--mask-suggested", "--csv", "fail.csv", "--html", "fail.html"}} {
			_, stderr := run(t, "", 1, slices.Concat(args, flags)...)
			if strings.Contains(stderr, "private") || strings.Contains(stderr, "SELECT") {
				t.Fatal("unsafe diagnostic")
			}
		}
	}
	if files, err := os.ReadDir("."); err != nil || len(files) != 2 {
		t.Fatal("failed report left partial output", err)
	}
}

func TestMaskSuggestionsLiveAndDiagnostics(t *testing.T) {
	isolatedCLI(t)
	t.Chdir(t.TempDir())
	dir := filepath.Join(t.TempDir(), "audit")
	t.Setenv(audit.Environment, dir)
	const sql = `SELECT 'private-value' AS customerEmail, 'private-label', 0 AS phone_count WHERE 0`
	out, _ := run(t, sql, 0, "--demo", "report", "--suggest-masks", "--json")
	if strings.TrimSpace(out) != `{"masked_columns":[],"suggestions":[{"index":0,"reason":"email"}]}` {
		t.Fatal("expected only the suggested index and reason")
	}
	checkHelpSchema(t, readCommandHelp(t, "report").Forms[0].Result, out, true)
	out, _ = run(t, sql, 0, "--demo", "report", "--mask-suggested", "--csv", "empty.csv", "--json")
	var summary export.Summary
	if err := json.Unmarshal([]byte(out), &summary); err != nil || summary.RowCount != 0 || summary.Metadata == nil || !slices.Equal(summary.Metadata.MaskedColumns, []int{0}) {
		t.Fatal("empty result lost receipt", err)
	}
	for _, flags := range [][]string{{"--suggest-masks"}, {"--mask-suggested", "--csv", "fail.csv"}} {
		for _, statement := range []string{"SELECT private_cell FROM private_table", "DELETE FROM orders", "SELECT 1; SELECT 2"} {
			_, stderr := run(t, statement, 1, append([]string{"--demo", "report", "--json"}, flags...)...)
			if strings.Contains(stderr, "private") || strings.Contains(stderr, "SELECT") || !json.Valid([]byte(stderr)) {
				t.Fatal("driver diagnostics exposed")
			}
		}
	}
	raw, err := os.ReadFile(filepath.Join(dir, "audit.jsonl"))
	if err != nil || strings.Contains(string(raw), "private") || strings.Contains(string(raw), "customerEmail") {
		t.Fatal("unsafe audit log", err)
	}
	if files, err := os.ReadDir("."); err != nil || len(files) != 1 {
		t.Fatal("unexpected files", err)
	}
}

func TestMaskSuggestionsUsage(t *testing.T) {
	isolatedCLI(t)
	t.Chdir(t.TempDir())
	for _, args := range [][]string{
		{"render", "--suggest-masks", "--csv", "out.csv"}, {"render", "--csv", "--suggest-masks"}, {"render", "--csv", "--mask-suggested"},
		{"render", "--suggest-masks", "--mask-suggested"}, {"render", "--suggest-masks", "--interactive"},
		{"render", "--suggest-masks=private"}, {"render", "--mask-suggested=private"}, {"render", "--suggest-masks", "--suggest-masks"},
		{"render", "--suggest-masks", "--limit", "1"}, {"report", "--dry-run", "--suggest-masks"},
		{"report", "--demo", "--suggest-masks", "--chart", "auto"}, {"report", "list", "--suggest-masks"},
		{"query", "--mask-suggested", "--demo"}, {"mcp", "--suggest-masks", "--demo"}, {"stats", "--mask-suggested"},
	} {
		_, stderr := run(t, `[{"email":"private"}]`, 2, append([]string{"--json"}, args...)...)
		if strings.Contains(stderr, "private") || !json.Valid([]byte(stderr)) {
			t.Fatal("unsafe usage diagnostic")
		}
	}
	if files, err := os.ReadDir("."); err != nil || len(files) != 0 {
		t.Fatal("usage errors wrote files", err)
	}
}
