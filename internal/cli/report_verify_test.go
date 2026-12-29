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
	"github.com/lealencar/lazydb/internal/export"
	"github.com/lealencar/lazydb/internal/testutil"
)

func TestSavedReportDelivery(t *testing.T) {
	reportMaskProfiles(t)
	dir := saveReportSQL(t, "orders", "SELECT {{note:text}} AS label, 'private_cell' AS email, 1 AS tag")
	savePreset(t, dir, "weekly", reviewPreset)
	dest := testutil.RealTempDir(t)
	path := filepath.Join(dest, "delivery.json")
	out, _ := run(t, "", 0, "report", "run", "--preset", "weekly", "--conn", "acme/prod",
		"--output-dir", dest, "--manifest", path, "--mask", "tag", "--keep-receipts", "2", "--json")
	checkHelpSchema(t, readCommandHelp(t, "report run").Forms[0].Result, out, true)
	var receipt export.Summary
	if err := json.Unmarshal([]byte(out), &receipt); err != nil || receipt.Manifest != path || len(receipt.Files) != 2 {
		t.Fatal(out, err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{dest, "private_cell", "email", "label", "tag", "note", "unlisted_value", "reader", "weekly", "SELECT", "acme"} {
		if bytes.Contains(raw, []byte(private)) {
			t.Fatalf("manifest leaked %s", private)
		}
	}
	for _, file := range receipt.Files {
		if data, err := os.ReadFile(file); err != nil || bytes.Count(data, []byte("[REDACTED]")) != 3 {
			t.Fatal("expected profile, preset and explicit masks", err)
		}
	}
	// Verification does not need the original configuration or database.
	cfg, err := config.Path()
	if err != nil || os.WriteFile(cfg, []byte("invalid"), 0600) != nil {
		t.Fatal("cannot isolate config")
	}
	t.Setenv("LAZYDB_DSN", "invalid")
	t.Setenv("MASK_TEST_URL", "")
	t.Chdir(t.TempDir())
	out, _ = run(t, "", 0, "report", "verify", path, "--require-mask", "0", "--require-mask", "1", "--require-mask", "2")
	var v export.Verification
	if err := json.Unmarshal([]byte(out), &v); err != nil || !v.OK || !slices.Equal(v.Declared.MaskedColumns, []int{0, 1, 2}) || strings.Contains(out, dest) {
		t.Fatal(out, err)
	}
	out, _ = run(t, "", 0, "report", "verify", path, "--format", "table")
	for _, want := range []string{"File integrity passed", "SHA-256", "Manifest declares", "complete", "masked columns [0 1 2]", "data quality"} {
		if !strings.Contains(out, want) {
			t.Fatal(out)
		}
	}
}

func TestReportVerifyFileSet(t *testing.T) {
	isolatedCLI(t)
	t.Chdir(testutil.RealTempDir(t))
	out, _ := run(t, "SELECT 123 AS n", 0, "--demo", "report", "--csv", "a.csv", "--html", "b.html", "--manifest", "delivery.json", "--format", "table")
	if !strings.Contains(out, "Manifest delivery.json") {
		t.Fatal(out)
	}
	verify := func(names ...string) export.Verification {
		t.Helper()
		var stdout, stderr bytes.Buffer
		args := append([]string{"report", "verify", "delivery.json", "--json"}, names...)
		code := Run(t.Context(), "test", args, nil, &stdout, &stderr)
		var v export.Verification
		if code != 1 || json.Unmarshal(stdout.Bytes(), &v) != nil || v.OK || !json.Valid(stderr.Bytes()) ||
			len(v.Observed.Files) != 2 || strings.Contains(stdout.String()+stderr.String(), "private") {
			t.Fatal(code, stdout.String(), stderr.String())
		}
		return v
	}
	if v := verify("--require-mask", "1"); !v.Observed.OK || !slices.Equal(v.MissingMasks, []int{1}) {
		t.Fatal(v)
	}
	if err := os.WriteFile("private.txt", []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	if v := verify(); v.Observed.ExtraFiles != 1 || v.Observed.OK {
		t.Fatal(v)
	}
	run(t, "", 0, "report", "verify", "delivery.json", "b.html", "a.csv", "--json")
	if v := verify("a.csv", "private.txt"); v.Observed.ExtraFiles != 1 || v.Observed.Files[1].Status != "not_selected" {
		t.Fatal(v)
	}
	data, err := os.ReadFile("a.csv")
	if err != nil || !bytes.Contains(data, []byte("123")) || os.WriteFile("a.csv", bytes.ReplaceAll(data, []byte("123"), []byte("456")), 0600) != nil {
		t.Fatal("cannot modify test output")
	}
	if err := os.Remove("b.html"); err != nil {
		t.Fatal(err)
	}
	if v := verify("a.csv", "b.html"); v.Observed.OK || v.Observed.Files[0].Status != "changed" || v.Observed.Files[1].Status != "missing" {
		t.Fatal(v)
	}
	if err := os.WriteFile("delivery.json", []byte(`{"version":1,"private":`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, msg := run(t, "", 1, "report", "verify", "delivery.json", "--json"); strings.Contains(msg, "private") {
		t.Fatal(msg)
	}
}

func TestDeliveryFlags(t *testing.T) {
	isolatedCLI(t)
	t.Chdir(t.TempDir())
	for _, args := range [][]string{
		{"report", "verify"}, {"report", "verify", "-"}, {"report", "verify", "m", "a", "A"},
		{"report", "verify", "m", "m"}, {"report", "verify", "m", "../file"},
		{"report", "verify", "m", "--conn", "private"}, {"report", "verify", "m", "--demo"},
		{"report", "verify", "m", "--preset", "private"}, {"report", "verify", "m", "--mask", "private"},
		{"report", "verify", "m", "--require-mask", "1", "--require-mask", "1"},
		{"report", "verify", "m", "--require-mask", "-1"}, {"report", "verify", "m", "--require-mask", "private"},
		{"report", "verify", "m", "--dry-run"}, {"report", "verify", "m", "--csv", "x"},
		{"report", "verify", "m", "--manifest", "m"}, {"report", "verify", "m", "--format", "csv"},
		{"report", "--csv", "x", "--require-mask", "1"}, {"report", "--manifest", "m"},
		{"report", "--chart", "auto", "--manifest", "m"}, {"report", "--csv", "x", "--manifest", "X"},
		{"report", "--csv", "x", "--manifest", "y/m"}, {"report", "--csv", "x", "--manifest", "-"},
		{"report", "--csv", "x", "--manifest", "m", "--manifest", "z"},
		{"report", "--csv", "x", "--manifest", "y/../m"}, {"report", "--csv", "x", "--manifest="},
		{"report", "run", "private_report", "--output-dir", "dir", "--output-format", "csv", "--manifest", "m"},
		{"report", "preview", "private_report", "--manifest", "m"}, {"report", "list", "--manifest", "m"},
		{"report", "incremental", "private_report", "--conn", "reader", "--csv", "x", "--lower", "1", "--upper", "2", "--manifest", "m"},
		{"report", "compare", "private_report", "--conn", "reader", "--period", "d", "--before", "2026-01", "--after", "2026-02", "--key", "id", "--value", "total", "--manifest", "m"},
		{"report", "bundle", "--receipt", "receipt.json", "--include", "orders.csv", "--zip", "x.zip", "--manifest", "m"},
		{"render", "--csv", "x", "--manifest", "m"}, {"query", "--manifest", "m"},
	} {
		_, msg := run(t, "SELECT 1", 2, append(args, "--json")...)
		if !json.Valid([]byte(msg)) || strings.Contains(msg, "private") {
			t.Fatal(args, msg)
		}
	}
	out, _ := run(t, "SELECT 1", 0, "report", "--csv", "private/out", "--manifest", "private/m", "--dry-run", "--json")
	if plan := readReportPlan(t, out); !slices.Contains(plan.Verified, "manifest_paths") || !slices.Equal(plan.Formats, []string{"csv"}) {
		t.Fatal(plan)
	}
	if files, err := os.ReadDir("."); err != nil || len(files) != 0 {
		t.Fatal("invalid flags or dry run created files", files, err)
	}
}

func TestBundleAfterReportVerification(t *testing.T) {
	isolatedCLI(t)
	t.Chdir(testutil.RealTempDir(t))
	receipt, _ := run(t, "SELECT id, customer_id FROM orders ORDER BY id", 0, "--demo", "report", "--csv", "orders.csv",
		"--mask", "customer_id", "--manifest", "private-manifest.json", "--require-complete", "--json")
	run(t, "", 0, "report", "verify", "private-manifest.json", "--require-mask", "1", "--json")
	if err := os.WriteFile("receipt.json", []byte(receipt), 0600); err != nil {
		t.Fatal(err)
	}
	// The trusted manifest can be stored elsewhere after verification.
	if err := os.Rename("private-manifest.json", "stored.json"); err != nil {
		t.Fatal(err)
	}
	bundle := []string{"report", "bundle", "--receipt", "receipt.json", "--zip", "orders.zip", "--json", "--include"}
	run(t, "", 2, append(bundle, "private-manifest.json")...)
	out, _ := run(t, "", 0, append(bundle, "orders.csv")...)
	var inv export.BundleInventory
	if err := json.Unmarshal([]byte(out), &inv); err != nil || len(inv.Files) != 1 || inv.Files[0].Name != "report.csv" ||
		inv.RowCount != 7 || !slices.Equal(inv.Metadata.MaskedColumns, []int{1}) || strings.Contains(out, "private") {
		t.Fatal(out, err)
	}
}
