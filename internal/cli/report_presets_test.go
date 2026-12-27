package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/reporttemplate"
)

func savePreset(t *testing.T, dir, name, definition string) string {
	t.Helper()
	path := filepath.Join(dir, name+".preset.toml")
	if err := os.WriteFile(path, []byte(definition), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

const reviewPreset = `report = "orders"
mask = ["label"]
formats = ["csv", "html"]
defaults = { note = "unlisted_value" }
`

func TestReportPresetDiscovery(t *testing.T) {
	isolatedCLI(t)
	out, _ := run(t, "", 0, "report", "presets")
	if strings.TrimSpace(out) != `{"presets":[]}` {
		t.Fatal(out)
	}
	dir := saveReportSQL(t, "orders", "SELECT {{note:text}} AS label, {{n:int}}, 'unlisted_sql'")
	savePreset(t, dir, "weekly", reviewPreset)
	savePreset(t, dir, "bad", "unlisted_invalid")
	savePreset(t, dir, "bad name", reviewPreset)
	path, _ := config.Path()
	if err := os.WriteFile(path, []byte("unlisted_profile"), 0600); err != nil {
		t.Fatal(err)
	}
	out, _ = run(t, "", 0, "report", "presets", "--json")
	if strings.TrimSpace(out) != `{"presets":["bad","weekly"]}` {
		t.Fatal(out)
	}
	out, _ = run(t, "", 0, "report", "list", "--json")
	if strings.TrimSpace(out) != `{"reports":["orders"]}` {
		t.Fatal(out)
	}
	for _, format := range []string{"table", "json"} {
		out, _ = run(t, "", 0, "report", "describe", "--preset", "weekly", "--format", format)
		if strings.Contains(out, "unlisted") || strings.Contains(out, "SELECT") || !strings.Contains(out, "note") || !strings.Contains(out, "orders") {
			t.Fatal(out)
		}
		if format == "json" && strings.TrimSpace(out) != `{"formats":["csv","html"],"has_theme":false,"mask_count":1,"name":"weekly","parameters":[{"name":"note","type":"text","required":false},{"name":"n","type":"int","required":true}],"report":"orders"}` {
			t.Fatal(out)
		}
		out, _ = run(t, "", 0, "--help", "--format", format, "--preset", "weekly", "--param", "note=unlisted_arg", "--dsn", "unlisted_target")
		if strings.Contains(out, "unlisted") || !strings.Contains(out, "report presets") || !strings.Contains(out, "--preset") {
			t.Fatal("missing or unsafe preset help")
		}
	}
	run(t, "", 2, "--conn", "broken", "report", "preview", "--preset", "weekly")
	out, _ = run(t, "", 0, "--demo", "report", "preview", "--preset", "weekly", "--param", "n=4")
	if !strings.Contains(out, `["[REDACTED]","4","unlisted_sql"]`) {
		t.Fatal(out)
	}
}

func TestReportPresetFlags(t *testing.T) {
	isolatedCLI(t)
	t.Setenv("LAZYDB_DSN", db.DemoDSN)
	dir := saveReportSQL(t, "orders", "SELECT {{note:text}} AS label")
	savePreset(t, dir, "weekly", reviewPreset)
	dest := t.TempDir()
	t.Chdir(dest)
	for _, args := range [][]string{
		{"report", "preview"}, {"report", "run", "--output-dir", dest},
		{"report", "describe", "--demo"}, {"report", "describe", "--mask", "label"},
		{"report", "list"}, {"report", "presets"}, {"report", "describe", "orders"},
		{"--demo", "report", "preview", "orders"}, {"--demo", "report", "preview", "--csv", "file"},
		{"--demo", "report", "preview", "--file", "-"}, {"--demo", "report", "preview", "--limit", "101"},
		{"--demo", "report", "run"}, {"--demo", "report", "run", "--csv", "one.csv"},
		{"--demo", "report", "run", "--output-dir", dest, "--output-format", "csv"},
		{"--demo", "report", "run", "--output-dir", dest, "--report-theme", "unlisted_path"},
		{"--demo", "report", "run", "--output-dir", dest, "--chart", "auto"},
		{"--demo", "report", "run", "--output-dir", dest, "--mask="},
		{"--demo", "report", "preview", "--param", "note=x", "--param", "note=unlisted"},
		{"--demo", "report", "preview", "--preset", "another"}, {"--demo", "report", "preview", "--dsn", "unlisted"},
		{"--demo", "report", "SELECT 1", "--csv", "out.csv"}, {"--demo", "query", "SELECT 1"}, {"render"},
	} {
		_, msg := run(t, "", 2, append(args, "--preset", "weekly", "--json")...)
		if !json.Valid([]byte(msg)) || strings.Contains(msg, "unlisted") {
			t.Fatal(msg)
		}
	}
	run(t, "", 2, "report", "presets", "--demo")
	if entries, err := os.ReadDir(dest); err != nil || len(entries) != 0 {
		t.Fatal(entries, err)
	}
}

func TestReportPresetInvalidDefinitions(t *testing.T) {
	isolatedCLI(t)
	dir := saveReportSQL(t, "orders", "SELECT {{note:text}} AS label")
	dest := t.TempDir()
	path, _ := config.Path()
	if err := os.WriteFile(path, []byte("unlisted_profile"), 0600); err != nil {
		t.Fatal(err)
	}
	check := func(name string) {
		t.Helper()
		// Invalid presets must fail before resolving the broken profile,
		// even if a CLI override would supply a valid value.
		for _, args := range [][]string{
			{"report", "describe"},
			{"--conn", "bad", "report", "preview", "--param", "note=unlisted_arg"},
			{"--conn", "bad", "report", "run", "--output-dir", dest, "--param", "note=unlisted_arg"},
		} {
			_, msg := run(t, "", 2, append(args, "--json", "--preset", name)...)
			if !json.Valid([]byte(msg)) || strings.Contains(msg, "unlisted") || strings.Contains(msg, "SELECT") {
				t.Fatal(msg)
			}
		}
	}
	for _, name := range []string{"", "../unlisted", "unlisted_absent", "unlisted.preset.toml"} {
		check(name)
	}
	for _, def := range []string{
		"", "unlisted_invalid", strings.Repeat("x", reporttemplate.MaxPresetBytes+1),
		reviewPreset + "dsn = 'unlisted_dsn'", reviewPreset + "sql = 'SELECT 1'", reviewPreset + "directory = 'unlisted_dir'",
		reviewPreset + "mask = ['other']", reviewPreset + "Mask = ['other']", reviewPreset + "theme = '../unlisted.json'",
		reviewPreset + "theme = 'unlisted.json'", reviewPreset + "theme = ''",
		strings.Replace(reviewPreset, "orders", "unlisted_report", 1),
		strings.Replace(reviewPreset, "label", " ", 1),
		strings.Replace(reviewPreset, `["label"]`, "[]", 1),
		strings.Replace(reviewPreset, "html", "csv", 1),
		strings.Replace(reviewPreset, "html", "unlisted", 1),
		strings.Replace(reviewPreset, "note", "unlisted_param", 1),
		strings.Replace(reviewPreset, `"unlisted_value"`, "12", 1),
	} {
		savePreset(t, dir, "bad", def)
		check("bad")
	}
	regular := savePreset(t, dir, "weekly", reviewPreset)
	if err := os.Symlink(regular, filepath.Join(dir, "link.preset.toml")); err == nil {
		check("link")
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(regular, 0644); err != nil {
			t.Fatal(err)
		}
		check("weekly")
	}
	if entries, err := os.ReadDir(dest); err != nil || len(entries) != 0 {
		t.Fatal(entries, err)
	}
}

func TestReportPresetFailuresRemoveOutputs(t *testing.T) {
	isolatedCLI(t)
	dest := t.TempDir()
	for _, tc := range []struct {
		query string
		extra []string
	}{
		{"SELECT {{note:text}} AS renamed", []string{"--mask", "renamed"}},
		{"SELECT {{note:text}} AS renamed WHERE 0", nil},
		{"SELECT {{note:text}} AS label WHERE 0", []string{"--mask", "unlisted_missing"}},
		{"SELECT {{note:text}} AS label FROM unlisted_table", nil},
		{"DELETE FROM orders WHERE status = {{note:text}}", nil},
	} {
		dir := saveReportSQL(t, "orders", tc.query)
		savePreset(t, dir, "weekly", reviewPreset)
		for _, args := range [][]string{{"preview"}, {"run", "--output-dir", dest}} {
			_, msg := run(t, "", 1, slices.Concat([]string{"--demo", "--preset", "weekly", "--json", "report"}, args, tc.extra)...)
			if !json.Valid([]byte(msg)) || strings.Contains(msg, "unlisted") || strings.Contains(msg, "SELECT") {
				t.Fatal(msg)
			}
		}
		if entries, err := os.ReadDir(dest); err != nil || len(entries) != 0 {
			t.Fatal(entries, err)
		}
	}
	saveReportSQL(t, "orders", "SELECT {{note:text}} AS label")
	_, msg := run(t, "", 1, "--dsn", "postgres://user:unlisted_password@host:bad/db", "report", "preview", "--preset", "weekly")
	if strings.Contains(msg, "unlisted") || !strings.Contains(msg, "target") {
		t.Fatal(msg)
	}
	csv, html := filepath.Join(dest, "orders.csv"), filepath.Join(dest, "orders.html")
	if err := os.WriteFile(html, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	run(t, "", 1, "--demo", "report", "run", "--preset", "weekly", "--csv", csv, "--html", html)
	if _, err := os.Stat(csv); !os.IsNotExist(err) {
		t.Fatal("left a partial CSV")
	}
	if data, err := os.ReadFile(html); err != nil || string(data) != "keep" {
		t.Fatal("changed existing HTML", err)
	}
}

func TestReportPresetProfileAndHelp(t *testing.T) {
	reportMaskProfiles(t)
	dir := saveReportSQL(t, "orders", "SELECT 'one' AS email, 'two' AS label, 'three' AS tag, 'four' AS keep")
	savePreset(t, dir, "private", "report = 'orders'\nmask = ['label']\nformats = ['csv']\n")
	for _, path := range []string{"report describe", "report preview", "report run"} {
		form := readCommandHelp(t, path).Forms[0]
		if form.Flags["preset"] == nil {
			t.Fatal("preset missing from", path)
		}
	}
	desc, _ := run(t, "", 0, "report", "describe", "--preset", "private", "--json")
	checkHelpSchema(t, readCommandHelp(t, "report describe").Forms[0].Result, desc, true)
	out, _ := run(t, "", 0, "--conn", "reader", "report", "preview", "--preset", "private", "--mask", "tag", "--json")
	if !strings.Contains(out, `["[REDACTED]","[REDACTED]","[REDACTED]","four"]`) {
		t.Fatal("preview needs profile, preset and per-call masks")
	}
	dest := filepath.Join(t.TempDir(), "out.csv")
	run(t, "", 0, "--conn", "reader", "report", "run", "--preset", "private", "--mask", "tag", "--csv", dest, "--json")
	csv, err := os.ReadFile(dest)
	if err != nil || !strings.Contains(string(csv), `"[REDACTED]","[REDACTED]","[REDACTED]","four"`) {
		t.Fatal("export needs the same three masks", err)
	}
}
