package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lealencar/lazydb/internal/config"
)

const themedSQL = `SELECT '2026-12-05' AS placed, '12345.6' AS total, '10000.25' AS units,
	'123456' AS email, '654321' AS tag, NULL AS missing, '<script>' AS description`

// Both clients use one demo URL. Only the exact saved profile identifies
// the correct theme and required masks, even with multiple batch workers.
func clientThemes(t *testing.T) string {
	t.Helper()
	reportMaskProfiles(t)
	dir := saveReportSQL(t, "orders", themedSQL)
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	cfg.Clients[0].ReportTheme = "br.json"
	cfg.Clients[1].ReportTheme = "us.json"
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	const columns = `"columns":{"placed":"date","total":"currency","units":"number","email":"currency","tag":"currency","missing":"date"}`
	for file, body := range map[string]string{
		"br.json":       `{"version":1,"brand":"Mar & Sol","primary":"#111144","logo":"mark.png","language":"pt-BR","currency":"BRL",` + columns + "}",
		"us.json":       `{"version":1,"brand":"Hill & Dale","primary":"#881122","language":"en-US","currency":"USD",` + columns + "}",
		"team.json":     `{"version":1,"title":"Preset team"}`,
		"override.json": `{"version":1,"title":"Flag title","brand":"Flag brand"}`,
	} {
		if err := os.WriteFile(filepath.Join(dir, file), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	logo, err := os.ReadFile(filepath.Join("..", "..", "docs", "report-themes", "harbor.png"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "mark.png"), logo, 0600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func themeOutput(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestBatchClientThemes(t *testing.T) {
	dir := clientThemes(t)
	args := []string{"batch", "report", "orders", "--clients", "acme,beta", "--output-dir", t.TempDir(),
		"--output-format", "csv", "--output-format", "html", "--concurrency", "2", "--json"}
	out, _ := run(t, "", 0, args...)
	got := batchReceipt(t, out)
	if got.Succeeded != 2 || got.Failed != 0 || strings.Contains(out, ".png") || strings.Contains(out, "12345.6") || strings.Contains(out, `"BRL"`) {
		t.Fatal(out)
	}
	identity := [][]string{
		{`lang="pt-BR"`, "Mar &amp; Sol", "#111144", "05/12/2026", "R$ 12.345,60", "10.000,25", "R$ 654.321,00", "1 linha", "img-src data:", "data:image/png;base64,"},
		{`lang="en-US"`, "Hill &amp; Dale", "#881122", "12/05/2026", "$12,345.60", "10,000.25", "$123,456.00", "1 row"},
	}
	for i, item := range got.Targets {
		s := item.Receipt
		if s == nil || len(s.Files) != 2 || !slices.Equal(s.Metadata.MaskedColumns, []int{3 + i}) {
			t.Fatal(out)
		}
		csv, page := themeOutput(t, s.Files[0]), themeOutput(t, s.Files[1])
		if !strings.Contains(csv, `"2026-12-05","12345.6","10000.25"`) || !strings.Contains(csv, `\N,"<script>"`) ||
			!strings.Contains(csv, "[REDACTED]") || strings.Contains(csv, []string{"123456", "654321"}[i]) {
			t.Fatal("incorrect CSV", csv)
		}
		for _, want := range append(identity[i], "&lt;script&gt;", "SQL NULL", "[REDACTED]") {
			if !strings.Contains(page, want) {
				t.Errorf("target %d missing %q", i, want)
			}
		}
		for _, unwanted := range append(identity[1-i], "<script>", "http://", "https://", "mark.png", "br.json", "us.json") {
			if strings.Contains(page, unwanted) {
				t.Errorf("target %d contains %q", i, unwanted)
			}
		}
	}

	// An explicit theme replaces the full identity on both workers.
	out, _ = run(t, "", 0, append(args, "--report-theme", filepath.Join(dir, "override.json"))...)
	for _, item := range batchReceipt(t, out).Targets {
		page := themeOutput(t, item.Receipt.Files[1])
		if !strings.Contains(page, "Flag brand") || !strings.Contains(page, ">12345.6<") || strings.Contains(page, "<img") {
			t.Error("batch theme override incomplete")
		}
	}
}

func TestClientThemePrecedence(t *testing.T) {
	dir := clientThemes(t)
	savePreset(t, dir, "custom", "report='orders'\nmask=['description']\nformats=['html']\ntheme='team.json'\n")
	savePreset(t, dir, "inherit", "report='orders'\nmask=['description']\nformats=['html']\n")
	flag := filepath.Join(dir, "override.json")
	for _, tc := range []struct {
		args         []string
		want, absent string
	}{
		{[]string{"--conn", "acme/prod", "report", themedSQL}, "Mar &amp; Sol", "Hill &amp; Dale"},
		{[]string{"--conn", "second", "report", "run", "orders"}, "Hill &amp; Dale", "Mar &amp; Sol"},
		{[]string{"--conn", "plain", "report", "run", "orders"}, "lazydb report", "R$"},
		{[]string{"--demo", "report", "run", "orders"}, "lazydb report", "Hill &amp; Dale"},
		{[]string{"--conn", "reader", "report", "run", "--preset", "inherit"}, "R$ 12.345,60", "Preset team"},
		{[]string{"--conn", "reader", "report", "run", "--preset", "custom"}, "Preset team", "Mar &amp; Sol"},
		{[]string{"--conn", "reader", "report", "run", "--preset", "custom", "--report-theme", flag}, "Flag brand", "Preset team"},
		{[]string{"--conn", "reader", "report", "run", "--preset", "custom", "--title", "One <two>"}, "One &lt;two&gt;", "Preset team"},
	} {
		path := filepath.Join(t.TempDir(), "out.html")
		run(t, "", 0, append(tc.args, "--html", path, "--json")...)
		page := themeOutput(t, path)
		if !strings.Contains(page, tc.want) || strings.Contains(page, tc.absent) {
			t.Errorf("wrong theme for %v", tc.args)
		}
		if slices.Contains(tc.args, "--preset") && strings.Count(page, "[REDACTED]") != 2 {
			t.Error("preset or required masks changed")
		}
	}
}

func TestClientThemeLocalAssetPreflight(t *testing.T) {
	dir := clientThemes(t)
	dest := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "mark.png"), []byte("<svg>private</svg>"), 0600); err != nil {
		t.Fatal(err)
	}
	batch := []string{"batch", "report", "orders", "--clients", "beta,acme", "--output-dir", dest, "--output-format", "html"}
	out, _ := run(t, "", 0, "--conn", "reader", "report", "run", "orders", "--html", filepath.Join(dest, "out.html"), "--dry-run", "--json")
	if !slices.Contains(readReportPlan(t, out).Deferred, "client_report_theme") {
		t.Fatal("profile lookup must remain deferred in single-report plans", out)
	}
	for _, args := range [][]string{
		{"config", "check"}, {"render", "--client", "acme", "--html", filepath.Join(dest, "preview.html")},
		{"--conn", "reader", "report", "run", "orders", "--html", filepath.Join(dest, "out.html")},
		batch, slices.Concat(batch, []string{"--dry-run"}),
	} {
		_, msg := run(t, "", 2, append(args, "--json")...)
		if !json.Valid([]byte(msg)) || !strings.Contains(msg, "logo") || strings.Contains(msg, "private") || strings.Contains(msg, "mark.png") {
			t.Fatal(msg)
		}
	}
	if files, err := os.ReadDir(dest); err != nil || len(files) != 0 {
		t.Fatal("asset validation left files", files, err)
	}
	// A broken logo on the owning client cannot block non-HTML output,
	// explicit replacements, live JSON previews or another client's report.
	run(t, "", 0, "--conn", "reader", "report", "run", "orders", "--csv", filepath.Join(dest, "raw.csv"))
	run(t, "", 0, "--conn", "reader", "report", "run", "orders", "--report-theme", filepath.Join(dir, "team.json"), "--html", filepath.Join(dest, "replaced.html"))
	run(t, "", 0, "--conn", "beta/prod", "report", "run", "orders", "--html", filepath.Join(dest, "other.html"))
	out, _ = run(t, "", 0, "--conn", "reader", "report", "preview", "orders", "--json")
	if !strings.Contains(out, `"2026-12-05","12345.6","10000.25","[REDACTED]"`) {
		t.Fatal(out)
	}
}
