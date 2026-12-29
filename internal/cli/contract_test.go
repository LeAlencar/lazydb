package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lealencar/lazydb/internal/contract"
	"github.com/lealencar/lazydb/internal/export"
	"github.com/lealencar/lazydb/internal/testutil"
)

const idContract = `{"version":1,"columns":[{"label":"id","types":["integer"],"nullable":false}]}`

func saveContract(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "private-contract.json")
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func checkContractFailure(t *testing.T, cmd, stderr, rule string, ordinal, row int) {
	t.Helper()
	var result struct {
		Error struct {
			Contract     contract.Violation
			Code, Action string
		}
	}
	if err := json.Unmarshal([]byte(stderr), &result); err != nil || result.Error.Code != "invalid_input" || result.Error.Action != "correct_input" ||
		result.Error.Contract != (contract.Violation{Rule: rule, Ordinal: ordinal, Row: row}) ||
		strings.Contains(stderr, "private") || strings.Contains(stderr, "SELECT") || strings.Contains(stderr, "[REDACTED]") {
		t.Fatal("unsafe or unexpected diagnostic", stderr)
	}
	doc := readCommandHelp(t, cmd)
	if doc.Forms[0].Flags["contract"] == nil {
		t.Fatal("missing flag", cmd)
	}
	checkHelpSchema(t, doc.ErrorSchema, stderr, true)
}

func TestContractStreamRollback(t *testing.T) {
	isolatedCLI(t)
	dir := t.TempDir()
	t.Chdir(dir)
	const spec = `{"version":1,"columns":[
		{"label":"private_id","types":["integer"],"nullable":false},
		{"label":"private_note","types":["text"],"nullable":false}]}`
	args := []string{"--demo", "report", "--mask", "private_note", "--json"}
	for _, format := range reportFormats {
		args = append(args, "--"+format, "private."+format)
	}

	// Observe the first flushed batch while the single query is still
	// running. The next batch violates the type after all files are open.
	calls := 0
	reportFaults.Store(t.Name(), func() error {
		calls++
		for _, path := range []string{"private.csv", "private.html"} {
			data, err := os.ReadFile(path)
			if err != nil || bytes.Count(data, []byte("[REDACTED]")) != 256 || bytes.Contains(data, []byte("private-cell")) {
				t.Error("missing or unmasked first batch", err)
			}
		}
		return nil
	})
	defer reportFaults.Delete(t.Name())
	const series = `WITH RECURSIVE seq(n) AS (VALUES(1) UNION ALL SELECT n+1 FROM seq WHERE n<300) SELECT `
	const tail = ` AS private_id, 'private-cell' AS private_note FROM seq`
	sql := series + fmt.Sprintf("CASE WHEN n=257 THEN lazydb_report_fault('%s') ELSE n END", t.Name()) + tail
	unique := strings.Replace(spec, `"version":1`, `"version":2,"unique":[[1,2]]`, 1)
	for _, tc := range []struct {
		sql, definition, rule string
		ordinal, row          int
	}{
		{sql, spec, "type", 1, 257},
		{series + "(n-1)%256+1" + tail, unique, "unique", 1, 257},
		{series + "n" + tail, strings.Replace(spec, `"version"`, `"min_rows":301,"version"`, 1), "min_rows", 301, 0},
		{series + "n" + tail, strings.Replace(spec, `"version"`, `"max_rows":256,"version"`, 1), "max_rows", 257, 0},
	} {
		_, msg := run(t, tc.sql, 1, append(args, "--contract", saveContract(t, tc.definition))...)
		checkContractFailure(t, "report", msg, tc.rule, tc.ordinal, tc.row)
		if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
			t.Fatal("partial outputs", files, err)
		}
		checkReportFilesClosed(t, dir)
	}
	if calls != 1 {
		t.Fatalf("observed %d query executions", calls)
	}
	out, _ := run(t, series+"n"+tail, 0, append(args, "--contract", saveContract(t, spec))...)
	var receipt export.Summary
	if err := json.Unmarshal([]byte(out), &receipt); err != nil || receipt.RowCount != 300 || len(receipt.Files) != len(reportFormats) {
		t.Fatal("cannot reuse destinations", err, out)
	}
}

func TestContractRulesMasked(t *testing.T) {
	reportMaskProfiles(t)
	t.Chdir(testutil.RealTempDir(t))
	const sql = `SELECT 'private-a' AS email, 'private-b' AS email UNION ALL SELECT 'private-c', 'private-d'`
	saveReportSQL(t, "orders", sql)
	const input = `{"columns":["email","email"],"rows":[["private-a","private-b"],["private-c","private-d"]]}`
	path := saveContract(t, `{"version":2,"columns":[
		{"label":"email","types":["text"],"nullable":false,"allowed":["[REDACTED]"]},
		{"label":"email","types":["text"],"nullable":false}],
		"comparisons":[{"left":1,"op":"=","right":2}],"unique":[[2]]}`)
	for _, tc := range []struct {
		cmd, input string
		args       []string
	}{
		{"report", sql, []string{"--demo", "report", "--mask", "email", "--csv", "private.csv", "--html", "private.html", "--manifest", "private.json"}},
		{"report run", "", []string{"--conn", "reader", "report", "run", "orders", "--csv", "private.csv", "--html", "private.html"}},
		{"render", input, []string{"render", "--mask", "email"}},
		{"render", input, []string{"render", "--mask", "email", "--csv", "private.csv", "--html", "private.html"}},
	} {
		_, msg := run(t, tc.input, 1, append(tc.args, "--contract", path, "--json")...)
		checkContractFailure(t, tc.cmd, msg, "unique", 2, 2)
		if files, err := os.ReadDir("."); err != nil || len(files) != 0 {
			t.Fatal("partial delivery", files, err)
		}
	}
	out, _ := run(t, input, 0, "render", "--mask", "email", "--contract", path, "--limit", "1", "--json")
	if strings.Contains(out, "private") || !strings.Contains(out, `"truncated":true`) || strings.Count(out, "[REDACTED]") != 2 {
		t.Fatal("masked local limit", out)
	}
}

func TestContractReportRunMasks(t *testing.T) {
	reportMaskProfiles(t)
	t.Chdir(t.TempDir())
	dir := saveReportSQL(t, "orders", `SELECT 7 AS email, 8 AS email, {{note:text}} AS label, 'private-cell' AS phone, '' AS extra`)
	savePreset(t, dir, "weekly", reviewPreset)
	const spec = `{"version":1,"columns":[
		{"label":"email","types":["text"],"nullable":false},
		{"label":"email","types":["%s"],"nullable":false},
		{"label":"label","types":["text"],"nullable":false},
		{"label":"phone","types":["text"],"nullable":false},
		{"label":"extra","types":["text"],"nullable":false}]}`
	args := []string{"--conn", "reader", "report", "run", "--preset", "weekly", "--param", "note=private-parameter",
		"--mask", "extra", "--mask-suggested", "--output-dir", ".", "--json", "--contract"}
	// Required masks cover both aliases. Neither value can pass integer
	// validation through the mask, even though the second source value is 8.
	_, msg := run(t, "", 1, append(args, saveContract(t, fmt.Sprintf(spec, "integer")))...)
	checkContractFailure(t, "report run", msg, "type", 2, 1)
	if files, err := os.ReadDir("."); err != nil || len(files) != 0 {
		t.Fatal("partial outputs", files, err)
	}
	out, _ := run(t, "", 0, append(args, saveContract(t, fmt.Sprintf(spec, "text")))...)
	checkSuggestedFiles(t, out, []int{0, 1, 2, 3, 4}, 5)
}

func TestContractEmptyAndTruncated(t *testing.T) {
	isolatedCLI(t)
	t.Chdir(t.TempDir())
	exact := strings.Replace(idContract, `"version"`, `"min_rows":1,"max_rows":1,"version"`, 1)
	one := saveContract(t, exact)
	empty := saveContract(t, strings.Replace(idContract, `"version"`, `"max_rows":0,"version"`, 1))
	args := []string{"--json", "--csv", "out.csv", "--html", "out.html", "--contract", one}
	for _, tc := range []struct {
		input, rule  string
		ordinal, row int
	}{
		{`{"columns":["private-id"],"rows":[]}`, "label", 1, 0},
		{`{"columns":["id","id"],"rows":[]}`, "column_count", 2, 0},
		{`{"columns":["id"],"rows":[]}`, "min_rows", 1, 0},
		{`[{"id":null}]`, "nullable", 1, 1},
		{`[{"id":""}]`, "type", 1, 1},
	} {
		_, msg := run(t, tc.input, 1, append([]string{"render"}, args...)...)
		checkContractFailure(t, "render", msg, tc.rule, tc.ordinal, tc.row)
		if files, err := os.ReadDir("."); err != nil || len(files) != 0 {
			t.Fatal("partial snapshots", files, err)
		}
	}
	_, msg := run(t, "SELECT 1 AS id WHERE 0", 1, append([]string{"--demo", "report"}, args...)...)
	checkContractFailure(t, "report", msg, "min_rows", 1, 0)
	run(t, "SELECT 1 AS id WHERE 0", 0, "--demo", "report", "--contract", empty, "--csv", "empty.csv")
	out, _ := run(t, `{"columns":["id"],"rows":[["001"],["private"]],"truncated":true}`, 0, append([]string{"render", "--limit", "1"}, args...)...)
	var receipt export.Summary
	if err := json.Unmarshal([]byte(out), &receipt); err != nil || receipt.RowCount != 1 || !receipt.Truncated || receipt.Metadata == nil ||
		!receipt.Metadata.OutputTruncated || receipt.Metadata.InputTruncated == nil || !*receipt.Metadata.InputTruncated {
		t.Fatal("lost input or output truncation", err, out)
	}
	out, _ = run(t, "SELECT id FROM orders ORDER BY id", 0, "--demo", "report", "--limit", "1", "--csv", "capped.csv", "--contract", one, "--json")
	if !strings.Contains(out, `"truncated":true`) {
		t.Fatal(out)
	}
}

func TestContractChartsAndBinary(t *testing.T) {
	isolatedCLI(t)
	t.Chdir(t.TempDir())
	path := saveContract(t, idContract)
	const sql = "SELECT x'31' AS id"
	for _, flags := range [][]string{{"--csv", "a.csv"}, {"--html", "a.html", "--chart", "auto"}} {
		_, msg := run(t, sql, 1, append([]string{"report", "--demo", "--contract", path, "--json"}, flags...)...)
		checkContractFailure(t, "report", msg, "type", 1, 1)
	}
	_, msg := run(t, "SELECT 'private-value' AS id", 1, "report", "--demo", "--contract", path, "--chart", "auto")
	if !strings.Contains(msg, "row 1, column 1") || strings.Contains(msg, "private") {
		t.Fatal(msg)
	}
	_, msg = run(t, "SELECT private_column FROM private_table", 1, "report", "--demo", "--contract", path, "--chart", "auto", "--html", "a.html", "--json")
	if strings.Contains(msg, "private") || strings.Contains(msg, "SELECT") {
		t.Fatal(msg)
	}
	run(t, sql, 0, "report", "--demo", "--contract", saveContract(t, strings.Replace(idContract, "integer", "binary", 1)), "--csv", "a.csv")
}

func TestContractFlags(t *testing.T) {
	isolatedCLI(t)
	t.Chdir(t.TempDir())
	path := saveContract(t, idContract)
	for _, args := range [][]string{
		{"query", "--demo", "--contract", path}, {"report", "preview", "missing", "--demo", "--contract", path},
		{"render", "--paged", "--interactive", "-f", "file", "--contract", path},
		{"render", "--contract", path, "--suggest-masks"}, {"render", "--contract", path, "--contract", path},
		{"render", "--csv", "--contract=" + path}, {"render", "--contract="}, {"render", "--contract", "-"},
		{"report", "--csv", "private.csv", "--dry-run", "--contract", saveContract(t, `{"private":"private-cell"}`)},
	} {
		_, msg := run(t, "SELECT 'private'", 2, append([]string{"--json"}, args...)...)
		if !json.Valid([]byte(msg)) || strings.Contains(msg, "private") || strings.Contains(msg, "SELECT") {
			t.Fatal(msg)
		}
	}
}

func TestContractPlan(t *testing.T) {
	isolatedReportPlan(t)
	path := saveContract(t, idContract)
	for _, args := range [][]string{{"report"}, {"report", "run", "private_report", "--param", "private_n=1", "--param", "private_date=2024-02-29"}} {
		out, _ := run(t, "SELECT private", 0, append(args, "--contract", path, "--csv", "private.csv", "--dry-run", "--json")...)
		plan := readReportPlan(t, out)
		if !slices.Contains(plan.Verified, "contract_syntax") || !slices.Contains(plan.Deferred, "result_contract") {
			t.Fatal(out)
		}
	}
}
