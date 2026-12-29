package cli

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/receipts"
)

func TestReceiptTrendSyntheticAnomaly(t *testing.T) {
	isolatedCLI(t)
	t.Chdir(t.TempDir())
	path := schemaFile(t, "reader", "CREATE TABLE orders(id INTEGER PRIMARY KEY)")
	dir := saveReportSQL(t, "orders", "SELECT id FROM orders")
	for i, n := range []int{10, 12, 11, 2} {
		db, err := sql.Open("sqlite", path)
		if err != nil {
			t.Fatal(err)
		}
		_, err = db.ExecContext(t.Context(), `DELETE FROM orders;
			WITH RECURSIVE seq(id) AS (VALUES(1) UNION ALL SELECT id+1 FROM seq WHERE id < ?)
			INSERT INTO orders SELECT id FROM seq`, n)
		if err != nil || db.Close() != nil {
			t.Fatal(err)
		}
		run(t, "", 0, "report", "run", "orders", "--conn", "reader", "--keep-receipts", "10",
			"--delivery-id", fmt.Sprintf("private_run_%d", i), "--csv", fmt.Sprintf("private_path_%d", i))
	}
	// No current template, database or export is needed to compare counts.
	for _, file := range []string{path, filepath.Join(dir, "orders.sql"), "private_path_3"} {
		if err := os.Remove(file); err != nil {
			t.Fatal(err)
		}
	}
	args := []string{"receipts", "trend", "orders", "--conn", "reader", "--window", "3", "--warn-percent", "90", "--warn-rows", "9"}
	out, _ := run(t, "", 0, append(args, "--json")...)
	checkHelpSchema(t, readCommandHelp(t, "receipts trend").Forms[0].Result, out, true)
	var got receipts.Trend
	if json.Unmarshal([]byte(out), &got) != nil || got.Status != "compared" || got.Current.RowCount != 2 ||
		!got.Warning || !got.Median.Warning || !got.Previous.Warning || got.Previous.DeltaRows != -9 || got.Median.ReferenceRows != 11 ||
		len(got.Baseline) != 3 || got.Baseline[1].RowCount != 12 || strings.Contains(out, "private_") {
		t.Fatal(out)
	}
	out, _ = run(t, "", 0, append(args, "--format", "table")...)
	for _, want := range []string{"Latest #4", "Previous #3", "Rolling median", "-9 (-81.82%)", "WARNING"} {
		if !strings.Contains(out, want) || strings.Contains(out, "private_") {
			t.Fatal(out)
		}
	}
}

func TestReceiptTrendPrivateScopes(t *testing.T) {
	reportMaskProfiles(t)
	t.Chdir(t.TempDir())
	const statement = "SELECT id, {{note:text}} AS email, 'private_sample' AS tag FROM orders WHERE id > {{min:int}}"
	dir := saveReportSQL(t, "orders", statement)
	savePreset(t, dir, "private_preset", `report = "orders"
mask = ["email"]
formats = ["csv"]
defaults = { note = "private_value", min = 100 }
`)
	var id int
	export := func(profile, runID string, flags ...string) {
		t.Helper()
		id++
		args := []string{"--conn", profile, "report", "run", "orders", "--keep-receipts", "20", "--csv", fmt.Sprintf("export%d", id)}
		if runID != "" {
			args = append(args, "--delivery-id", "private_delivery_"+runID)
		}
		if len(flags) == 0 {
			flags = []string{"--param", "min=0100", "--param", "note=private_value"}
		}
		run(t, "", 0, append(args, flags...)...)
	}
	compare := func(profile string) receipts.Trend {
		t.Helper()
		out, _ := run(t, "", 0, "receipts", "trend", "orders", "--conn", profile, "--json")
		var got receipts.Trend
		if json.Unmarshal([]byte(out), &got) != nil || strings.Contains(out, "private_") || strings.Contains(out, "acme") ||
			strings.Contains(out, "export") || strings.Contains(out, "provenance") {
			t.Fatal(out)
		}
		return got
	}
	export("reader", "")
	if got := compare("acme/prod"); got.Status != "unknown_scope" || got.Current != nil || got.Warning {
		t.Fatal(got)
	}
	export("acme/prod", "first")
	export("reader", "first")
	export("reader", "different", "--param", "min=100", "--param", "note=private_other")
	saveReportSQL(t, "orders", statement+" -- private_change")
	export("reader", "changed")
	saveReportSQL(t, "orders", statement)
	export("reader", "incomplete", "--param", "note=private_value", "--param", "min=100", "--limit", "2")
	export("reader", "masked", "--param", "note=private_value", "--param", "min=100", "--mask", "tag")
	export("beta/prod", "first")
	run(t, "", 0, "report", "run", "--preset", "private_preset", "--conn", "acme/prod", "--keep-receipts", "20",
		"--csv", "preset.csv", "--delivery-id", "private_delivery_last")
	t.Setenv("MASK_TEST_URL", "")
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	got := compare("reader")
	if got.Status != "insufficient_history" || got.Profile != "reader" || got.Current.ID != 9 || got.Median != nil ||
		len(got.Baseline) != 1 || got.Baseline[0].ID != 3 || got.Previous.DeltaRows != 0 ||
		got.Excluded != (receipts.Exclusions{UnknownScope: 1, DifferentScope: 3, Retries: 1, Incomplete: 1}) {
		t.Fatalf("%+v", got)
	}
	if got := compare("beta/prod"); got.Profile != "second" || got.Current.ID != 8 || len(got.Baseline) != 0 {
		t.Fatal(got)
	}
	raw, err := os.ReadFile(filepath.Join(receiptDir(t), "receipts.db"))
	if err != nil || bytes.Contains(raw, []byte("private_")) || bytes.Contains(raw, []byte("MASK_TEST_URL")) ||
		bytes.Contains(raw, []byte("SELECT ")) || bytes.Contains(raw, []byte("demo:")) || bytes.Contains(raw, []byte(`"acme"`)) {
		t.Fatal("private trend input in storage", err)
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	cfg.Clients[0].Name = "replacement"
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	if got := compare("replacement/prod"); got.Status != "unknown_scope" || got.Current != nil {
		t.Fatal("profile reassignment exposed former owner", got)
	}
	if err := os.Remove(filepath.Join(filepath.Dir(receiptDir(t)), receiptKey)); err != nil {
		t.Fatal(err)
	}
	if got := compare("second"); got.Status != "unknown_scope" || got.Current != nil {
		t.Fatal("missing key must not imply matching ownership", got)
	}
}

func TestReceiptTrendTargetAndKeyFailure(t *testing.T) {
	reportMaskProfiles(t)
	t.Chdir(t.TempDir())
	saveReportSQL(t, "sales", "SELECT 1 AS id")
	args := []string{"report", "run", "sales", "--conn", "plain", "--keep-receipts", "10"}
	run(t, "", 0, append(args, "--delivery-id", "one", "--csv", "one.csv", "--dry-run")...)
	key := filepath.Join(filepath.Dir(receiptDir(t)), receiptKey)
	if _, err := os.Stat(key); !os.IsNotExist(err) {
		t.Fatal("dry run created a key")
	}
	run(t, "", 0, append(args, "--delivery-id", "one", "--csv", "one.csv")...)
	other := schemaFile(t, "other", "CREATE TABLE synthetic(id INT)")
	t.Setenv("MASK_TEST_URL", config.SQLiteDSN(other))
	run(t, "", 0, append(args, "--delivery-id", "two", "--csv", "two.csv")...)
	compare := []string{"receipts", "trend", "sales", "--conn", "plain", "--json"}
	out, _ := run(t, "", 0, compare...)
	var trend receipts.Trend
	if json.Unmarshal([]byte(out), &trend) != nil || trend.Excluded.DifferentScope != 1 || trend.Previous != nil {
		t.Fatal("changed targets compared", out)
	}
	if err := os.WriteFile(key, []byte("private_invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	code := Run(t.Context(), "test", append(args, "--delivery-id", "private_third", "--csv", "three.csv", "--json"), nil, &stdout, &stderr)
	if code != 0 || !json.Valid(stdout.Bytes()) || !json.Valid(stderr.Bytes()) || !strings.Contains(stderr.String(), "unknown scope") ||
		strings.Contains(stdout.String()+stderr.String(), "private_") {
		t.Fatal("key failure affected export or leaked input", code, stdout.String(), stderr.String())
	}
	out, _ = run(t, "", 0, compare...)
	if !strings.Contains(out, `"status":"unknown_scope"`) || strings.Contains(out, "row_count") {
		t.Fatal("unavailable provenance must block the comparison", out)
	}
}
