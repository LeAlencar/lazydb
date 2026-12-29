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
)

func TestReportNamedConnection(t *testing.T) {
	isolatedCLI(t)
	dir := t.TempDir()
	file := filepath.Join(dir, "isolated-customer.db")
	if err := os.WriteFile(file, nil, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLIENT_DSN", config.SQLiteDSN(file))
	run(t, "", 0, "connections", "add", "client", "--production", "--env", "CLIENT_DSN", "--json")
	csv, html := filepath.Join(dir, "rows.csv"), filepath.Join(dir, "rows.html")
	const sql = "WITH RECURSIVE seq(n) AS (SELECT 1 UNION ALL SELECT n+1 FROM seq WHERE n < 1031) SELECT n, 'private-label <data>' AS label FROM seq ORDER BY n"
	out, _ := run(t, sql, 0, "--conn", "client", "report", "--csv", csv, "--html", html, "--title", "Client & Co", "--json")
	var result export.Summary
	if err := json.Unmarshal([]byte(out), &result); err != nil || result.RowCount != 1031 || result.Truncated || !slices.Equal(result.Files, []string{csv, html}) {
		t.Fatal(err, out)
	}
	for _, s := range []string{"isolated-customer", "private-label", "SELECT", "sqlite:"} {
		if strings.Contains(out, s) {
			t.Fatal("unexpected data in receipt")
		}
	}
	data, err := os.ReadFile(csv)
	if err != nil || bytes.Count(data, []byte("\n")) != 1032 || !bytes.Contains(data, []byte("private-label <data>")) {
		t.Fatal("incomplete csv", err)
	}
	data, err = os.ReadFile(html)
	if err != nil || !bytes.Contains(data, []byte("Client &amp; Co")) || bytes.Count(data, []byte("private-label &lt;data&gt;")) != 1031 {
		t.Fatal("incomplete html", err)
	}
	t.Setenv("CLIENT_DSN", "")
	_, stderr := run(t, sql, 2, "--conn", "client", "report", "--csv", filepath.Join(dir, "missing.csv"), "--json")
	if !strings.Contains(stderr, "CLIENT_DSN") || strings.Contains(stderr, "isolated-customer") {
		t.Fatal("expected private lookup failure")
	}
}

// Run against the same opt-in drivers and targets as the CLI query contract.
func checkReport(t *testing.T, sql string, target ...string) {
	t.Helper()
	dir := t.TempDir()
	csv, html := filepath.Join(dir, "test.csv"), filepath.Join(dir, "test.html")
	args := append([]string{"report", "--csv", csv, "--html", html, "--json"}, target...)
	out, _ := run(t, sql, 0, args...)
	var receipt export.Summary
	if err := json.Unmarshal([]byte(out), &receipt); err != nil || receipt.RowCount != 2 || receipt.Truncated {
		t.Fatalf("unexpected report summary: %s", out)
	}
	csvData, err := os.ReadFile(csv)
	if err != nil || bytes.Count(csvData, []byte(`"42",\N`)) != 2 {
		t.Fatalf("CSV failed to preserve SQL NULL: %v", err)
	}
	htmlData, err := os.ReadFile(html)
	if err != nil || bytes.Count(htmlData, []byte(`class="null">SQL NULL`)) != 2 {
		t.Fatalf("HTML failed to preserve SQL NULL: %v", err)
	}
}

func TestReportScopeAndErrors(t *testing.T) {
	isolatedCLI(t)
	dir := t.TempDir()
	output := filepath.Join(dir, "demo.html")
	path := filepath.Join(dir, "test.sql")
	const sql = "SELECT id FROM orders ORDER BY id"
	if err := os.WriteFile(path, []byte(sql), 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"report", sql}, {"report", sql, "--csv", "-"}, {"report", sql, "--html", output, "--csv", output},
		{"report", sql, "--csv", output, "--title", "orphan"}, {"query", sql, "--csv", output}, {"report", sql, "--html", output, "--limit", "0"},
		{"report", sql, "--html", output, "--file", path}, {"query", sql, "--limit", "10001"},
	} {
		_, stderr := run(t, "", 2, append([]string{"--demo", "--json"}, args...)...)
		if !json.Valid([]byte(stderr)) {
			t.Fatal(args, stderr)
		}
	}
	for _, sql := range []string{"DELETE FROM orders", "SELECT 1; SELECT 2"} {
		run(t, sql, 1, "--demo", "report", "--html", output)
		if _, err := os.Stat(output); !os.IsNotExist(err) {
			t.Fatal("partial file left after error")
		}
	}
	out, _ := run(t, "", 0, "--demo", "report", "-f", path, "--html", output, "--limit", "2", "--format", "table")
	if !strings.Contains(out, "2 rows · truncated by --limit") || !strings.Contains(out, output) {
		t.Fatal(out)
	}
	run(t, sql, 1, "--demo", "report", "--html", output)
	out, _ = run(t, sql, 0, "--demo", "report", "--csv", filepath.Join(dir, "big.csv"), "--limit", "20000")
	if !strings.Contains(out, "\"row_count\":7") || !strings.Contains(out, "\"truncated\":false") {
		t.Fatal(out)
	}
}
