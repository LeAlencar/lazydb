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
	"github.com/lealencar/lazydb/internal/export"
	"github.com/lealencar/lazydb/internal/receipts"
)

func receiptDir(t *testing.T) string {
	t.Helper()
	path, err := config.Path()
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(filepath.Dir(path), "report-history")
}

func TestReceiptsPrivateHistory(t *testing.T) {
	reportMaskProfiles(t)
	saveReportSQL(t, "orders", `SELECT id, {{private_param:text}} AS email, 'private_sample' AS private_label FROM orders ORDER BY id`)
	t.Chdir(t.TempDir())
	out, _ := run(t, "", 0, "report", "run", "orders", "--conn", "acme/prod", "--param", "private_param=private_value",
		"--limit", "2", "--html", "private_html", "--csv", "private_csv", "--title", "private_title", "--keep-receipts", "5", "--json")
	var original export.Summary
	if err := json.Unmarshal([]byte(out), &original); err != nil || !slices.Equal(original.Files, []string{"private_csv", "private_html"}) {
		t.Fatal("expected unchanged export receipt", err)
	}
	checkHelpSchema(t, readCommandHelp(t, "report run").Forms[0].Result, out, true)
	raw, err := os.ReadFile(filepath.Join(receiptDir(t), "receipts.db"))
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"SELECT", "private_param", "private_value", "private_sample", "private_label", "private_title", "email", "MASK_TEST_URL", "acme/prod"} {
		if bytes.Contains(raw, []byte(forbidden)) {
			t.Errorf("unexpected private field %q in storage", forbidden)
		}
	}

	run(t, "SELECT 1", 0, "--demo", "report", "--keep-receipts", "5", "--csv", "second")
	// With no usable profile or target the history still works offline.
	path, err := config.Path()
	if err != nil || os.WriteFile(path, []byte("invalid"), 0600) != nil {
		t.Fatal("cannot isolate config")
	}
	t.Setenv("MASK_TEST_URL", "")
	t.Chdir(t.TempDir())
	listSchema := readCommandHelp(t, "receipts list").Forms[0].Result
	list := func(args ...string) receipts.Page {
		t.Helper()
		data, _ := run(t, "", 0, append([]string{"receipts", "list"}, args...)...)
		checkHelpSchema(t, listSchema, data, true)
		if strings.Contains(data, "private_") || strings.Contains(data, "second") || strings.Contains(data, `"path"`) {
			t.Fatal("path exposed by history listing")
		}
		var page receipts.Page
		if json.Unmarshal([]byte(data), &page) != nil || page.Receipts == nil {
			t.Fatal("invalid list")
		}
		return page
	}
	page := list("--limit", "1")
	if !page.Truncated || len(page.Receipts) != 1 || page.Receipts[0].Truncated || page.Receipts[0].Target != "demo" || page.Receipts[0].ID != 2 {
		t.Fatal("incorrect first page", page)
	}
	for _, args := range [][]string{{"--before-id", "2"}, {"READ"}, {"OrdErs"}, {"--output-format", "csv", "--output-format", "html"}} {
		page = list(args...)
		if len(page.Receipts) != 1 || page.Truncated {
			t.Fatal("incorrect filtered page", page)
		}
		r := page.Receipts[0]
		if r.Time.IsZero() || r.ID != 1 || r.Report != "orders" || r.Profile != "reader" || r.Target != "saved" || !r.Truncated || r.RowCount != 2 ||
			r.Metadata.Completeness != "incomplete" || r.Metadata.Limit != 2 || !slices.Equal(r.Metadata.MaskedColumns, []int{1}) ||
			!slices.Equal(r.Files, []receipts.File{{Format: "csv", Status: "available"}, {Format: "html", Status: "available"}}) {
			t.Fatal("incorrect masked receipt", r)
		}
	}
	if len(list("private_csv").Receipts) != 0 || len(list("--output-format", "parquet").Receipts) != 0 {
		t.Fatal("private filenames must not be searchable")
	}
	out, _ = run(t, "", 0, "receipts", "list", "--format", "table", "reader")
	if strings.Contains(out, "private") || !strings.Contains(out, "incomplete") || !strings.Contains(out, "masked columns [1]") {
		t.Fatal("unexpected terminal list", out)
	}
	out, _ = run(t, "", 0, "receipts", "paths", "1", "--json")
	checkHelpSchema(t, readCommandHelp(t, "receipts paths").Forms[0].Result, out, true)
	var paths receipts.Paths
	if json.Unmarshal([]byte(out), &paths) != nil || len(paths.Files) != 2 || filepath.Base(paths.Files[0].Path) != "private_csv" ||
		!filepath.IsAbs(paths.Files[0].Path) || filepath.Base(paths.Files[1].Path) != "private_html" {
		t.Fatal("expected explicit recorded locations")
	}
	if err := os.Rename(paths.Files[1].Path, "moved"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(paths.Files[0].Path, []byte("replacement"), 0600); err != nil {
		t.Fatal(err)
	}
	if files := list("reader").Receipts[0].Files; files[0].Status != "changed" || files[1].Status != "missing" {
		t.Fatal("stale file status", files)
	}
	run(t, "", 2, "receipts", "clear")
	if len(list().Receipts) != 2 {
		t.Fatal("unconfirmed clear")
	}
	out, _ = run(t, "", 0, "receipts", "clear", "--yes", "--json")
	if strings.TrimSpace(out) != `{"cleared":2}` || len(list().Receipts) != 0 {
		t.Fatal("clear failed")
	}
	if data, err := os.ReadFile(paths.Files[0].Path); err != nil || string(data) != "replacement" {
		t.Fatal("replacement file changed")
	}
	if _, err := os.Stat("moved"); err != nil {
		t.Fatal(err)
	}
	run(t, "", 1, "receipts", "paths", "1")
}

func TestReceiptsDirectPresetAndAudit(t *testing.T) {
	isolatedCLI(t)
	t.Chdir(t.TempDir())
	auditDir := filepath.Join(t.TempDir(), "audit")
	t.Setenv("LAZYDB_AUDIT_DIR", auditDir)
	if err := os.WriteFile("unlisted_database", nil, 0600); err != nil {
		t.Fatal(err)
	}
	dir := saveReportSQL(t, "orders", "SELECT {{note:text}} AS label")
	savePreset(t, dir, "weekly", reviewPreset)
	run(t, "", 0, "--sqlite", "unlisted_database", "report", "run", "--preset", "weekly", "--output-dir", ".", "--keep-receipts", "3")
	out, _ := run(t, "", 0, "receipts", "list", "orders", "--json")
	var page receipts.Page
	if json.Unmarshal([]byte(out), &page) != nil || len(page.Receipts) != 1 {
		t.Fatal("missing direct receipt")
	}
	r := page.Receipts[0]
	if r.Target != "direct" || r.Profile != "" || len(r.Files) != 2 || !slices.Equal(r.Metadata.MaskedColumns, []int{0}) {
		t.Fatal("wrong direct receipt", r)
	}
	raw, err := os.ReadFile(filepath.Join(receiptDir(t), "receipts.db"))
	if err != nil || bytes.Contains(raw, []byte("unlisted_")) || bytes.Contains(raw, []byte("weekly")) {
		t.Fatal("stored private preset or database details", err)
	}
	run(t, "", 0, "receipts", "paths", "1", "--format", "table")
	run(t, "", 0, "receipts", "clear", "--yes")
	log, err := os.ReadFile(filepath.Join(auditDir, "audit.jsonl"))
	if err != nil || bytes.Count(log, []byte(`"action":"receipts `)) != 3 ||
		bytes.Contains(log, []byte("orders")) || bytes.Contains(log, []byte("unlisted_")) {
		t.Fatal("receipt commands must leave the separate audit log intact and private", err)
	}
}

func TestReceiptsOptInAndErrors(t *testing.T) {
	isolatedCLI(t)
	t.Chdir(t.TempDir())
	run(t, "SELECT 1", 0, "--demo", "report", "--csv", "ordinary")
	run(t, "SELECT 1", 0, "--demo", "report", "--csv", "plan", "--keep-receipts", "3", "--dry-run")
	run(t, "SELECT * FROM missing_table", 1, "--demo", "report", "--csv", "failed", "--keep-receipts", "1")
	run(t, "SELECT 1", 1, "--demo", "report", "--csv", "ordinary", "--keep-receipts", "1")
	run(t, "", 0, "receipts", "list")
	run(t, "", 0, "receipts", "clear", "--yes")
	run(t, "", 1, "receipts", "paths", "1")
	for _, args := range [][]string{
		{"receipts"}, {"receipts", "list", "--limit", "101"}, {"receipts", "list", "--before-id", "0"},
		{"receipts", "list", "--limit", "0"}, {"receipts", "list", "--yes"}, {"receipts", "clear", "--yes=false"},
		{"receipts", "clear", "--yes", "--yes"}, {"receipts", "clear", "--yes", "private_value"},
		{"receipts", "list", "--output-format", "private_value"}, {"receipts", "list", "--conn", "private_value"},
		{"receipts", "list", "--format", "csv"}, {"receipts", "paths"}, {"receipts", "paths", "0"},
		{"receipts", "paths", "private_value"}, {"receipts", "list", "--limit", "private_value"},
		{"report", "--demo", "--csv", "x", "--keep-receipts", "0"}, {"report", "--demo", "--csv", "x", "--keep-receipts", "1001"},
		{"report", "--demo", "--csv", "x", "--keep-receipts", "1", "--keep-receipts", "2"},
		{"report", "preview", "orders", "--demo", "--keep-receipts", "1"}, {"report", "--chart", "auto", "--keep-receipts", "1"},
		{"query", "--demo", "--before-id", "2"}, {"render", "--csv", "x", "--keep-receipts", "2"}, {"mcp", "--demo", "--keep-receipts", "1"},
	} {
		_, stderr := run(t, "", 2, append(args, "--json")...)
		if !json.Valid([]byte(stderr)) || strings.Contains(stderr, "private_value") {
			t.Fatal("expected redacted usage error", args, stderr)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var out, stderr bytes.Buffer
	if Run(ctx, "test", []string{"--demo", "report", "SELECT 1", "--csv", "cancelled", "--keep-receipts", "1"}, nil, &out, &stderr) != 1 || out.Len() != 0 {
		t.Fatal("cancelled report succeeded")
	}
	if _, err := os.Stat(receiptDir(t)); !os.IsNotExist(err) {
		t.Fatal("history created without a successful opted-in export")
	}
	if err := os.MkdirAll(receiptDir(t), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(receiptDir(t), "receipts.db"), []byte("private_invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	stderr.Reset()
	if Run(t.Context(), "test", []string{"--demo", "report", "SELECT 1", "--csv", "saved", "--keep-receipts", "1", "--json"}, nil, &out, &stderr) != 0 ||
		!json.Valid(out.Bytes()) || !json.Valid(stderr.Bytes()) || !strings.Contains(stderr.String(), `"warning"`) || strings.Contains(stderr.String(), receiptDir(t)) {
		t.Fatal("bad store changed export success or leaked details")
	}
	_, msg := run(t, "", 1, "receipts", "list", "--json")
	if !json.Valid([]byte(msg)) || strings.Contains(msg, receiptDir(t)) || strings.Contains(msg, "private_invalid") {
		t.Fatal("history error leaked details")
	}
}
