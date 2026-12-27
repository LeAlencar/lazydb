package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lealencar/lazydb/internal/audit"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/sshtunnel"
)

func isolatedReportPlan(t *testing.T) {
	t.Helper()
	isolatedCLI(t)
	// A usable fallback would run a real query. Explicit profiles would
	// fail even to load. Neither should affect planning.
	t.Setenv("LAZYDB_DSN", db.DemoDSN)
	saveReportSQL(t, "private_report", "SELECT {{private_n:int}}, {{private_n:int}}, {{private_date:date}} FROM private_table")
	path, err := config.Path()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("private invalid config"), 0600); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv(audit.Environment, filepath.Join(dir, "private_audit"))
	t.Cleanup(func() {
		if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
			t.Errorf("dry run created output or audit files: %v, %v", files, err)
		}
	})
}

func readReportPlan(t *testing.T, out string) reportPlan {
	t.Helper()
	var plan reportPlan
	if err := json.Unmarshal([]byte(out), &plan); err != nil || !plan.DryRun {
		t.Fatalf("missing JSON plan: %v, %s", err, out)
	}
	for _, forbidden := range []string{"private", "SELECT", "2024-02-29", "postgres://", `"row_count"`, `"truncated"`, `"files":`} {
		if strings.Contains(out, forbidden) {
			t.Fatalf("unexpected %q in plan: %s", forbidden, out)
		}
	}
	for _, check := range []string{"target_resolution", "database_permissions", "sql_syntax", "read_only_execution", "result_columns"} {
		if !slices.Contains(plan.Deferred, check) || slices.Contains(plan.Verified, check) {
			t.Fatalf("missing deferred check %q: %s", check, out)
		}
	}
	return plan
}

func TestReportDryRunSQL(t *testing.T) {
	isolatedReportPlan(t)
	const sql = "SELECT 'private_value' AS private_label"
	path := filepath.Join(t.TempDir(), "private.sql")
	if err := os.WriteFile(path, []byte(sql), 0600); err != nil {
		t.Fatal(err)
	}
	base := []string{"report", "--dry-run", "--parquet", "private.parquet", "--html", "private.html",
		"--pdf", "private.pdf", "--csv", "private.csv", "--xlsx", "private.xlsx", "--title", "private_title",
		"--mask", "private_x, private_y", "--mask", "private_y", "--limit", "17"}
	for _, args := range [][]string{
		{sql}, {"--file", path, "--conn", "private_profile", "--json"},
		{"-f", "-", "--dsn", "postgres://private:private@private:bad/private", "--format", "json"},
		{"--sqlite", "private_missing.db"}, {"--demo", sql},
	} {
		out, _ := run(t, sql, 0, slices.Concat(base, args)...)
		plan := readReportPlan(t, out)
		if plan.Source != "sql" || plan.Destination != "files" || !slices.Equal(plan.Formats, []string{"csv", "pdf", "html", "xlsx", "parquet"}) ||
			plan.Limit != 17 || plan.MaskCount != 3 || plan.ParameterCount != 0 ||
			!slices.Contains(plan.Verified, "mask_syntax") || !slices.Contains(plan.Deferred, "mask_matches") ||
			!slices.Contains(plan.Deferred, "write_permissions") {
			t.Fatal(out)
		}
	}
	out, _ := run(t, sql, 0, "--dry-run", "report", "--csv", "private.csv", "--format", "table")
	for _, want := range []string{"Dry run", "csv", "unlimited", "Verified offline", "Deferred", "result columns", "write permissions"} {
		if !strings.Contains(out, want) || strings.Contains(out, "private") {
			t.Fatal(out)
		}
	}
	out, _ = run(t, sql, 0, "report", "--dry-run", "--chart", "auto", "--format", "table")
	if !strings.Contains(out, "stdout") || !strings.Contains(out, "chart data") || strings.Contains(out, "write permissions") {
		t.Fatal(out)
	}
}

func TestReportDryRunTemplate(t *testing.T) {
	isolatedReportPlan(t)
	theme := filepath.Join(t.TempDir(), "private.json")
	if err := os.WriteFile(theme, []byte(`{"version":1,"title":"private_title"}`), 0600); err != nil {
		t.Fatal(err)
	}
	base := []string{"--conn", "private_profile", "report", "run", "private_report", "--dry-run",
		"--param", "private_date=2024-02-29", "--param=private_n=7", "--mask", "private_mask"}
	out, _ := run(t, "", 0, append(base, "--output-dir", "private_missing", "--output-format", "html",
		"--output-format", "csv", "--report-theme", theme, "--chart", "bar", "--x", "private_x", "--y", "private_y", "--json")...)
	plan := readReportPlan(t, out)
	if plan.Source != "template" || plan.Destination != "directory" || !slices.Equal(plan.Formats, []string{"csv", "html"}) ||
		plan.Limit != defaultLimit || plan.Chart != "bar" || plan.ParameterCount != 2 || plan.MaskCount != 1 ||
		!slices.Contains(plan.Verified, "parameter_binding") || !slices.Contains(plan.Verified, "report_theme") ||
		!slices.Contains(plan.Deferred, "destination_availability") || !slices.Contains(plan.Deferred, "chart_data") {
		t.Fatal(out)
	}
	out, _ = run(t, "", 0, append(base, "--pdf", "private.pdf", "--format", "table")...)
	if !strings.Contains(out, "parameter binding") || !strings.Contains(out, "pdf") || strings.Contains(out, "private") || strings.Contains(out, "2024-02-29") {
		t.Fatal(out)
	}
}

func TestReportDryRunSkipsCredentials(t *testing.T) {
	isolatedKeyringCLI(t)
	t.Setenv("PRIVATE_CLIENT_URL", "postgres://private:private@private.invalid/db")
	t.Setenv("SSH_AUTH_SOCK", "")
	// The keyring entry and known_hosts file are deliberately absent.
	dir := t.TempDir()
	cfg := config.Config{Connections: []config.Connection{
		{Name: "private_keyring", Keyring: "dsn-" + strings.Repeat("0", 32)},
		{Name: "private_ssh", Env: "PRIVATE_CLIENT_URL", SSH: &sshtunnel.Config{
			User: "private", Host: "private.invalid", KnownHosts: filepath.Join(dir, "private_hosts"),
		}},
	}}
	if err := config.Save(&cfg); err != nil {
		t.Fatal(err)
	}
	saveReportSQL(t, "private_report", "SELECT 1")
	for _, profile := range cfg.Connections {
		out, _ := run(t, "", 0, "--conn", profile.Name, "report", "run", "private_report",
			"--output-dir", dir, "--output-format", "csv", "--dry-run=true", "--json")
		plan := readReportPlan(t, out)
		if plan.Limit != 0 || plan.ParameterCount != 0 || plan.MaskCount != 0 || slices.Contains(plan.Deferred, "mask_matches") {
			t.Fatal(out)
		}
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
		t.Fatal(files, err)
	}
}

func TestReportDryRunDisabled(t *testing.T) {
	isolatedCLI(t)
	dir := t.TempDir()
	t.Setenv(audit.Environment, filepath.Join(dir, "audit"))
	dest := filepath.Join(dir, "live.csv")
	out, _ := run(t, "", 0, "--demo", "report", "--dry-run=false", "SELECT 1", "--csv", dest, "--json")
	if !strings.Contains(out, `"row_count":1`) {
		t.Fatal(out)
	}
	for _, path := range []string{dest, filepath.Join(dir, "audit", "audit.jsonl")} {
		if info, err := os.Stat(path); err != nil || info.Size() == 0 {
			t.Fatal("missing live report or audit log", err)
		}
	}
}

func TestReportDryRunErrors(t *testing.T) {
	isolatedReportPlan(t)
	saveReportSQL(t, "invalid", "SELECT {{private_n:private_type}}")
	saveReportSQL(t, "fixed", "SELECT 1")
	for _, args := range [][]string{
		{"report", "--csv", "private.csv"}, {"report", "-f", "private_missing.sql", "--csv", "private.csv"},
		{"report", "SELECT 1", "-f", "private.sql", "--csv", "private.csv"},
		{"report", "SELECT 1"}, {"report", "SELECT 1", "--csv", "-"},
		{"report", "SELECT 1", "--csv", "private", "--pdf", "private"},
		{"report", "SELECT 1", "--csv", "a", "--csv", "b"},
		{"report", "SELECT 1", "--csv", "a", "--title", "private"},
		{"report", "SELECT 1", "--html", "a", "--title", "\xff"},
		{"report", "SELECT 1", "--html", "a", "--report-theme", "private_missing.json"},
		{"report", "SELECT 1", "--csv", "a", "--chart", "auto"},
		{"report", "SELECT 1", "--csv", "a", "--limit", "0"},
		{"report", "SELECT 1", "--csv", "a", "--mask", "private,"},
		{"report", "SELECT 1", "--csv", "a", "--param", "private=1"},
		{"report", "SELECT 1", "--csv", "a", "--conn", "private", "--demo"},
		{"report", "run", "invalid", "--csv", "a"},
		{"report", "run", "fixed", "--output-dir", ".", "--output-format", "csv", "--csv", "private"},
		{"report", "run", "fixed", "--output-dir", ".", "--output-format", "csv", "--output-format", "csv"},
		{"report", "preview", "private_report", "--demo"}, {"report", "describe", "private_report"},
		{"report", "list"}, {"query", "SELECT 1", "--demo"}, {"render"},
	} {
		checkPlanError(t, append([]string{"--json", "--dry-run"}, args...)...)
	}
	base := []string{"report", "run", "private_report", "--dry-run", "--csv", "private.csv", "--json"}
	for _, params := range [][]string{
		{}, {"--param", "private_n=private_value"}, {"--param", "private_date=2023-02-29"},
		{"--param", "private_n=1", "--param", "private_n=2"}, {"--param", "private_unknown=private"},
	} {
		checkPlanError(t, slices.Concat(base, params)...)
	}
	// Errors before flag parsing completes must also bypass audit setup.
	checkPlanError(t, "--limit=private", "report", "--dry-run", "--json")
	checkPlanError(t, "--limit=private", "report", "--dry-run", "--format", "json")
	checkPlanError(t, "report", "--unknown=private", "--dry-run", "--json")
	checkPlanError(t, "report", "--dry-run=private", "--json")
	checkPlanError(t, "report", "SELECT 1", "--csv", "--dry-run", "--json")
	checkPlanError(t, "report", "SELECT 1", "--csv", "a", "--dry-run", "--dry-run=false", "--json")
	_, msg := run(t, "", 2, "--limit=private", "report", "--dry-run", "--format", "table")
	if !strings.HasPrefix(msg, "lazydb:") || strings.Contains(msg, "private") {
		t.Fatal(msg)
	}
}

func checkPlanError(t *testing.T, args ...string) {
	t.Helper()
	_, msg := run(t, "", 2, args...)
	var reply struct {
		Error struct{ Code, Action, Message string }
	}
	if json.Unmarshal([]byte(msg), &reply) != nil || reply.Error.Code != "invalid_input" || reply.Error.Action != "correct_input" ||
		reply.Error.Message == "" || strings.Contains(msg, "private") || strings.Contains(msg, "SELECT") {
		t.Fatalf("unexpected dry run error for %v: %s", args, msg)
	}
}

func TestReportDryRunPreset(t *testing.T) {
	isolatedReportPlan(t)
	dir := saveReportSQL(t, "orders", "SELECT {{note:text}} AS label, 'private' AS extra")
	savePreset(t, dir, "private", reviewPreset)
	args := []string{"report", "run", "--dry-run", "--preset", "private", "--mask", "extra", "--output-dir", "private_dir", "--json"}
	for _, named := range []bool{false, true} {
		if named {
			args = append(args, "--conn", "private_profile")
		}
		out, _ := run(t, "", 0, args...)
		plan := readReportPlan(t, out)
		if plan.MaskCount != 2 || plan.ParameterCount != 1 || !slices.Equal(plan.Formats, []string{"csv", "html"}) ||
			slices.Contains(plan.Deferred, "required_profile_masks") != named || strings.Contains(out, "unlisted_value") {
			t.Fatal("wrong preset plan or unresolved profile masks", out)
		}
		checkHelpSchema(t, readCommandHelp(t, "report run").Forms[0].Result, out, true)
	}
}
