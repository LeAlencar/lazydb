package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/export"
	"github.com/lealencar/lazydb/internal/receipts"
)

func TestRequireCompleteSavedReport(t *testing.T) {
	reportMaskProfiles(t)
	saveReportSQL(t, "orders", "SELECT id, 'private_value' AS email, status AS tag FROM orders ORDER BY id LIMIT {{count:int}}")
	dir := t.TempDir()
	args := []string{"--conn", "reader", "report", "run", "orders", "--output-dir", dir, "--mask", "tag",
		"--limit", "1", "--require-complete", "--keep-receipts", "1", "--json"}
	for _, format := range reportFormats {
		args = append(args, "--output-format", format)
	}
	reject := func() {
		t.Helper()
		_, msg := run(t, "", 1, append(args, "--param", "count=2")...)
		checkErrorCode(t, msg, "export_incomplete", "review_completeness")
		if strings.Contains(msg, "private") || strings.Contains(msg, "SELECT") || strings.Contains(msg, "email") {
			t.Fatal("disclosed report input", msg)
		}
		checkReportFilesClosed(t, dir)
	}
	reject()
	if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
		t.Fatal("partial report files", files, err)
	}
	if _, err := os.Stat(receiptDir(t)); !os.IsNotExist(err) {
		t.Fatal("failed export touched receipt history", err)
	}
	// The SQL limit defines the result, so the same export cap now fits.
	out, _ := run(t, "", 0, append(args, "--param", "count=1")...)
	var s export.Summary
	if err := json.Unmarshal([]byte(out), &s); err != nil || len(s.Files) != len(reportFormats) || s.RowCount != 1 ||
		s.Metadata == nil || s.Metadata.Completeness != "complete" || !slices.Equal(s.Metadata.MaskedColumns, []int{1, 2}) {
		t.Fatal(out, err)
	}
	data, err := os.ReadFile(s.Files[0])
	if err != nil || bytes.Count(data, []byte("[REDACTED]")) != 2 || bytes.Contains(data, []byte("private_value")) {
		t.Fatal("required and explicit masks must apply", err)
	}
	reject()
	out, _ = run(t, "", 0, "receipts", "list", "--json")
	var page receipts.Page
	if err := json.Unmarshal([]byte(out), &page); err != nil || len(page.Receipts) != 1 || page.Receipts[0].ID != 1 ||
		page.Receipts[0].Metadata.Completeness != "complete" || len(page.Receipts[0].Files) != len(s.Files) {
		t.Fatal("strict rejection changed the saved receipt", out, err)
	}
	for _, file := range page.Receipts[0].Files {
		if file.Status != "available" {
			t.Fatal("lost completed export", file)
		}
	}
}

func TestRequireCompleteBatchRetry(t *testing.T) {
	isolatedCLI(t)
	small := schemaFile(t, "small", "CREATE TABLE orders(id INT); INSERT INTO orders VALUES (1)")
	run(t, "", 0, "connections", "add", "large", "--env", "BATCH_LARGE_URL")
	t.Setenv("BATCH_LARGE_URL", db.DemoDSN)
	saveReportSQL(t, "orders", "SELECT id, 'private_value' AS label FROM orders")
	args := []string{"batch", "report", "orders", "--target", "small", "--target", "large", "--mask", "label",
		"--limit", "1", "--output-dir", t.TempDir(), "--output-format", "csv", "--output-format", "html", "--concurrency", "2", "--json"}
	strict := append(args, "--require-complete")
	var out, stderr bytes.Buffer
	if code := Run(t.Context(), "test", strict, nil, &out, &stderr); code != 1 || !json.Valid(stderr.Bytes()) ||
		strings.Contains(out.String()+stderr.String(), "private_value") {
		t.Fatal(code, out.String(), stderr.String())
	}
	got := batchReceipt(t, out.String())
	if !got.RequireComplete || got.Failed != 1 || got.Succeeded != 1 || got.Targets[0].Status != "succeeded" ||
		got.Targets[1].Status != "failed" || got.Targets[1].Stage != "export" || got.Targets[1].ErrorCode != "export_incomplete" ||
		got.Targets[1].Receipt != nil {
		t.Fatal(out.String())
	}
	if entries, err := os.ReadDir(filepath.Dir(got.Manifest)); err != nil || len(entries) != 2 || entries[1].Name() != "target-001" {
		t.Fatal("failed batch left partial output", entries, err)
	}
	retry := []string{"--retry-failed", got.Manifest}
	run(t, "", 2, slices.Concat(args, retry)...)
	t.Setenv("BATCH_LARGE_URL", config.SQLiteDSN(small))
	result, _ := run(t, "", 0, slices.Concat(strict, retry)...)
	next := batchReceipt(t, result)
	if !next.RequireComplete || next.Succeeded != 1 || next.Failed != 0 || next.Targets[0].Status != "skipped" ||
		next.Targets[1].Status != "succeeded" || next.Manifest == got.Manifest {
		t.Fatal(result)
	}
	for _, s := range []*export.Summary{got.Targets[0].Receipt, next.Targets[1].Receipt} {
		if s == nil || len(s.Files) != 2 || s.Metadata.Completeness != "complete" {
			t.Fatal("missing complete target receipt", s)
		}
		for _, path := range s.Files {
			data, err := os.ReadFile(path)
			if err != nil || !bytes.Contains(data, []byte("[REDACTED]")) || bytes.Contains(data, []byte("private_value")) {
				t.Fatal("lost or unmasked batch export", err)
			}
		}
	}
}

func TestRequireCompleteFileFlags(t *testing.T) {
	isolatedCLI(t)
	dir := t.TempDir()
	t.Chdir(dir)
	for _, name := range []string{"report", "report run", "render", "batch report", "report preview", "query"} {
		flag := readCommandHelp(t, name).Forms[0].Flags["require-complete"]
		if name == "report preview" || name == "query" {
			if flag != nil {
				t.Fatalf("unexpected flag for %s", name)
			}
		} else if flag == nil || flag.Type != "bool" || flag.Default != "false" {
			t.Fatalf("invalid flag for %s", name)
		}
	}
	for _, args := range [][]string{
		{"render"}, {"render", "--interactive"}, {"report", "--demo", "--chart", "auto"},
		{"report", "preview", "orders", "--demo"}, {"query", "--demo"}, {"workbook", "--xlsx", "rows.xlsx"},
		{"report", "--demo", "--csv"}, {"render", "--csv", "rows.csv", "--require-complete=false"},
	} {
		_, msg := run(t, "SELECT 1", 2, append(args, "--require-complete", "--json")...)
		checkErrorCode(t, msg, "invalid_input", "correct_input")
	}
	out, _ := run(t, "SELECT 1", 0, "report", "--csv", "rows.csv", "--dry-run", "--require-complete", "--json")
	if !slices.Contains(readReportPlan(t, out).Deferred, "completeness") {
		t.Fatal(out)
	}
	const sql = "WITH RECURSIVE seq(n) AS (SELECT 1 UNION ALL SELECT n+1 FROM seq WHERE n < 201) SELECT n FROM seq"
	_, msg := run(t, sql, 1, "--demo", "report", "--chart", "auto", "--html", "rows.html", "--require-complete", "--json")
	checkErrorCode(t, msg, "export_incomplete", "review_completeness")
	_, msg = run(t, "label\nprivate_value\n", 1, "render", "--input", "csv", "--mask", "label",
		"--csv", "rows.csv", "--html", "rows.html", "--require-complete", "--json")
	checkErrorCode(t, msg, "export_unverified", "review_completeness")
	if strings.Contains(msg, "private_value") {
		t.Fatal("disclosed input", msg)
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
		t.Fatal("unexpected files", files, err)
	}
	if err := os.WriteFile("existing.html", []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	_, msg = run(t, `[{"n":1}]`, 1, "render", "--csv", "rows.csv", "--html", "existing.html", "--require-complete", "--json")
	checkErrorCode(t, msg, "export_conflict", "choose_new_file")
	if data, err := os.ReadFile("existing.html"); err != nil || string(data) != "original" {
		t.Fatal("changed existing file", err)
	}
	if _, err := os.Stat("rows.csv"); !os.IsNotExist(err) {
		t.Fatal("left new file after destination conflict", err)
	}
}
