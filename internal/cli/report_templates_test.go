package cli

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/export"
)

func saveReportSQL(t *testing.T, name, sql string) string {
	t.Helper()
	path, err := config.Path()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(filepath.Dir(path), "reports")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name+".sql"), []byte(sql), 0600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestReportTemplateDiscovery(t *testing.T) {
	isolatedCLI(t)
	out, _ := run(t, "", 0, "report", "list", "--json")
	if strings.TrimSpace(out) != `{"reports":[]}` {
		t.Fatal(out)
	}
	dir := saveReportSQL(t, "sales", "SELECT {{month:month}}, {{month:month}}, 'private'")
	saveReportSQL(t, "sales-all", "SELECT 1")
	saveReportSQL(t, ".hidden", "SELECT 1")
	saveReportSQL(t, "invalid name", "SELECT 1")
	if err := os.Mkdir(filepath.Join(dir, "dir.sql"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "sales.sql"), filepath.Join(dir, "link.sql")); err == nil {
		run(t, "", 2, "report", "describe", "link")
	}
	// Discovery must work with an invalid URL and unreadable profile data.
	path, _ := config.Path()
	if err := os.WriteFile(path, []byte("private invalid config"), 0600); err != nil {
		t.Fatal(err)
	}
	out, _ = run(t, "", 0, "report", "list", "--json")
	if strings.TrimSpace(out) != `{"reports":["sales","sales-all"]}` {
		t.Fatal(out)
	}
	out, _ = run(t, "", 0, "report", "describe", "sales", "--json")
	if strings.TrimSpace(out) != `{"name":"sales","parameters":[{"name":"month","type":"month","required":true}]}` {
		t.Fatal(out)
	}
	out, _ = run(t, "", 0, "report", "describe", "sales-all")
	if strings.TrimSpace(out) != `{"name":"sales-all","parameters":[]}` {
		t.Fatal(out)
	}
	out, _ = run(t, "", 0, "report", "describe", "sales", "--format", "table")
	if !strings.Contains(out, "month") || strings.Contains(out, "private") {
		t.Fatal(out)
	}
	out, _ = run(t, "", 0, "--help", "--json")
	for _, field := range []string{`"report list"`, `"report describe"`, `"report run"`, `"param"`, `"{{name:type}}"`, `"month":"YYYY-MM"`} {
		if !strings.Contains(out, field) {
			t.Errorf("missing discovery field %s", field)
		}
	}
}

func TestReportTemplateValidationBeforeTarget(t *testing.T) {
	isolatedCLI(t)
	saveReportSQL(t, "sales", "SELECT {{month:month}}")
	saveReportSQL(t, "invalid", "SELECT {{p:private}}")
	path, _ := config.Path()
	if err := os.WriteFile(path, []byte("private invalid config"), 0600); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(t.TempDir(), "sales.csv")
	for _, args := range [][]string{
		{"report", "list", "--demo=false"}, {"report", "list", "--yes=false"},
		{"report", "list", "extra"}, {"report", "describe"}, {"report", "describe", "sales", "extra"},
		{"report", "list", "--timeout", "2s"}, {"report", "list", "--conn", "client"}, {"report", "list", "--csv", dest},
		{"report", "describe", "sales", "--limit", "1"}, {"report", "describe", "sales", "--demo"},
		{"report", "describe", "../private"}, {"report", "describe", "sales.sql"}, {"report", "describe", "missing"},
		{"query", "SELECT 1", "--param", "p=private"}, {"report", "SELECT 1", "--csv", dest, "--param", "p=private"},
		{"report", "list", "--param", "p=private"}, {"report", "run", "sales", "--param", "month=2026-12"},
	} {
		_, msg := run(t, "", 2, append([]string{"--json"}, args...)...)
		if !json.Valid([]byte(msg)) || strings.Contains(msg, "private") {
			t.Fatal(msg)
		}
	}
	base := []string{"--json", "--conn", "client", "report", "run", "--csv", dest}
	for _, args := range [][]string{
		{}, {"invalid"}, {"../private"}, {"sales", "extra"}, {"sales"},
		{"sales", "--param", "month=2026-12", "-f", "private.sql"},
		{"sales", "--param=month=2026-12", "--param", "month=private"},
		{"sales", "--param", "month=2026-12", "--param", "private=other"},
		{"sales", "--param", "month=private"}, {"sales", "--param", "private"},
		{"sales", "--param", "month=2026-12", "--csv", "private"},
		{"sales", "--param", "month=2026-12", "--conn", "private"},
		{"sales", "--param", "month=2026-12", "--limit=private"},
		{"sales", "--param", "month=2026-12", "--unknown=private"},
	} {
		_, msg := run(t, "", 2, append(slices.Clone(base), args...)...)
		if !json.Valid([]byte(msg)) || strings.Contains(msg, "private") {
			t.Fatal(msg)
		}
	}
	// A valid invocation reaches the broken profile and fails at runtime.
	_, msg := run(t, "", 1, append(base, "sales", "--param", "month=2026-12")...)
	if strings.Contains(msg, "private") || !strings.Contains(msg, "target") {
		t.Fatal(msg)
	}
	if _, err := os.Stat(dest); !os.IsNotExist(err) {
		t.Fatal("created a file before validation")
	}
}

func TestReportTemplateStreaming(t *testing.T) {
	isolatedCLI(t)
	saveReportSQL(t, "sales", `WITH RECURSIVE seq(n) AS (SELECT 1 UNION ALL SELECT n+1 FROM seq WHERE n < 301)
		SELECT n, {{month:month}} AS cycle FROM seq ORDER BY n`)
	dir := t.TempDir()
	csvFile, htmlFile := filepath.Join(dir, "sales.csv"), filepath.Join(dir, "sales.html")
	args := []string{"--demo", "report", "run", "sales", "--param", "month=2026-12", "--html", htmlFile, "--csv", csvFile, "--title", "Monthly", "--json"}
	out, _ := run(t, "ignored", 0, append(args, "--limit", "256")...)
	var receipt export.Summary
	if err := json.Unmarshal([]byte(out), &receipt); err != nil || receipt.RowCount != 256 || !receipt.Truncated ||
		!slices.Equal(receipt.Files, []string{csvFile, htmlFile}) || strings.Contains(out, "2026-12") {
		t.Fatal(out)
	}
	html, err := os.ReadFile(htmlFile)
	if err != nil || !bytes.Contains(html, []byte("Monthly")) || bytes.Count(html, []byte("2026-12")) != 256 {
		t.Fatal("incomplete HTML", err)
	}
	if err := os.Remove(csvFile); err != nil {
		t.Fatal(err)
	}
	_, msg := run(t, "", 1, args...)
	if !strings.Contains(msg, "already exists") {
		t.Fatal(msg)
	}
	if _, err := os.Stat(csvFile); !os.IsNotExist(err) {
		t.Fatal("left partial CSV")
	}
	if data, err := os.ReadFile(htmlFile); err != nil || !bytes.Equal(data, html) {
		t.Fatal("clobbered existing HTML", err)
	}
	if err := os.Remove(htmlFile); err != nil {
		t.Fatal(err)
	}
	out, _ = run(t, "", 0, args...)
	if err := json.Unmarshal([]byte(out), &receipt); err != nil || receipt.RowCount != 301 || receipt.Truncated {
		t.Fatal(out)
	}
}

func TestReportTemplateReadOnlyAndErrors(t *testing.T) {
	isolatedCLI(t)
	dest := filepath.Join(t.TempDir(), "out.csv")
	args := []string{"--demo", "report", "run", "test", "--param", "p=private-value", "--csv", dest, "--json"}
	for _, sql := range []string{
		"SELECT {{p:text}} FROM private_table",
		"DELETE FROM orders WHERE status = {{p:text}}",
		"SELECT {{p:text}}; SELECT 2",
	} {
		saveReportSQL(t, "test", sql)
		_, msg := run(t, "", 1, args...)
		if strings.Contains(msg, "private") || strings.Contains(msg, "SELECT") || !json.Valid([]byte(msg)) {
			t.Fatal(msg)
		}
		if _, err := os.Stat(dest); !os.IsNotExist(err) {
			t.Fatal("left partial output")
		}
	}
	saveReportSQL(t, "test", "SELECT {{p:text}} AS label")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var out, stderr bytes.Buffer
	if code := Run(ctx, "test", args, strings.NewReader(""), &out, &stderr); code != 1 || out.Len() > 0 || !json.Valid(stderr.Bytes()) || !strings.Contains(stderr.String(), "canceled") {
		t.Fatal("unexpected cancellation response", code, out.String(), stderr.String())
	}
	if _, err := os.Stat(dest); !os.IsNotExist(err) {
		t.Fatal("cancellation left partial output")
	}
	saveReportSQL(t, "fixed", "SELECT 1 AS sample_id")
	run(t, "", 0, "--demo", "report", "run", "fixed", "--csv", dest, "--json")
}

// Each target is either the in-memory demo or an explicit, isolated test DSN.
// Exercise the real saved profile, driver bindings, streaming and CSV writer.
func TestReportTemplateIntegration(t *testing.T) {
	for driver, env := range map[string]string{
		"sqlite": "", "postgres": "LAZYDB_TEST_DSN", "mysql": "LAZYDB_TEST_MYSQL_DSN",
		"mariadb": "LAZYDB_TEST_MARIADB_DSN", "oracle": "LAZYDB_TEST_ORACLE_DSN", "sqlserver": "LAZYDB_TEST_SQLSERVER_DSN",
	} {
		t.Run(driver, func(t *testing.T) {
			dsn := db.DemoDSN
			if env != "" {
				dsn = os.Getenv(env)
				if dsn == "" {
					t.Skip("set " + env + " to an isolated test database")
				}
			}
			isolatedCLI(t)
			t.Setenv("CLIENT_DSN", dsn)
			run(t, "", 0, "connections", "add", "client", "--env", "CLIENT_DSN")
			statement := "SELECT {{note:text}} AS label_a, {{n:int}} AS amount, {{month:month}} AS cycle, {{note:text}} AS label_b, {{ok:bool}} AS active_flag, {{day:date}} AS report_day"
			if driver == "oracle" {
				statement += " FROM dual"
			}
			saveReportSQL(t, "sales", statement)
			dest := filepath.Join(t.TempDir(), "sales.csv")
			const value = "O'Brien,東京 = 'x'; --"
			args := []string{"sales", "--param", "month=2026-12",
				"--param", "day=2024-02-29", "--param", "note=" + value, "--param=n=-19", "--param", "ok=true", "--json"}
			out, _ := run(t, "", 0, append([]string{"--conn", "client", "report", "run", "--csv", dest}, args...)...)
			if !strings.Contains(out, `"row_count":1,"truncated":false`) || strings.Contains(out, "O'Brien") {
				t.Fatal(out)
			}
			data, err := os.ReadFile(dest)
			if err != nil {
				t.Fatal(err)
			}
			rows, err := csv.NewReader(bytes.NewReader(data)).ReadAll()
			if err != nil || len(rows) != 2 || len(rows[1]) != 6 || !strings.EqualFold(rows[0][0], "label_a") ||
				!slices.Equal(rows[1][:4], []string{value, "-19", "2026-12", value}) ||
				!slices.Contains([]string{"1", "true", "t"}, rows[1][4]) || rows[1][5] != "2024-02-29" {
				t.Fatalf("unexpected bound result %v, err %v", rows, err)
			}
			out, _ = run(t, "", 0, append([]string{"--conn", "client", "report", "preview", "--limit", "1"}, args...)...)
			var sample struct {
				Columns   []string
				Rows      [][]string
				RowCount  int `json:"row_count"`
				Truncated bool
			}
			if err := json.Unmarshal([]byte(out), &sample); err != nil || sample.RowCount != 1 || sample.Truncated ||
				len(sample.Rows) != 1 || !slices.Equal(sample.Columns, rows[0]) || !slices.Equal(sample.Rows[0], rows[1]) {
				t.Fatal("preview differs from report run", err)
			}
			checkBoundMaskSuggestions(t, statement, args)
			t.Run("compare", func(t *testing.T) { checkBoundReportCompare(t, driver) })
		})
	}
}
