package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/lealencar/lazydb/internal/export"
)

func TestReportDirectoryHelp(t *testing.T) {
	out, _ := run(t, "", 0, "--help", "--json")
	var guide struct {
		Flags     map[string]any
		Templates struct {
			Formats []string `json:"output_formats"`
		}
	}
	if err := json.Unmarshal([]byte(out), &guide); err != nil || guide.Flags["output-dir"] == nil ||
		guide.Flags["output-format"] == nil || !slices.Equal(guide.Templates.Formats, []string{"csv", "pdf", "html", "xlsx", "parquet"}) {
		t.Fatal("missing report directory options", err)
	}
}

func TestReportDirectoryValidation(t *testing.T) {
	isolatedCLI(t)
	saveReportSQL(t, "sales", "SELECT 1")
	dir := t.TempDir()
	file := filepath.Join(dir, "private")
	if err := os.WriteFile(file, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"report", "SELECT 1"}, {"report", "list"}, {"report", "describe", "sales"},
		{"query", "SELECT 1"}, {"render"}, {"report", "run", "../private"},
	} {
		run(t, "", 2, append(args, "--output-dir", dir, "--output-format", "csv", "--json")...)
	}
	base := []string{"--demo", "report", "run", "sales", "--json"}
	for _, args := range [][]string{
		{"--output-dir", dir}, {"--output-format", "csv"}, {"--output-dir=", "--output-format", "csv"},
		{"--output-dir", "-", "--output-format", "csv"}, {"--output-dir", "\xff", "--output-format", "csv"},
		{"--output-dir", dir, "--output-format="}, {"--output-dir", dir, "--output-format", "private"},
		{"--output-dir", dir, "--output-format", "csv,html"},
		{"--output-dir", dir, "--output-format", "html", "--output-format", "html"},
		{"--output-dir", dir, "--output-format", "xlsx", "--title", "private"},
		{"--output-dir", dir, "--output-format", "csv", "--output-dir", dir},
		{"--output-dir", dir, "--output-format", "csv", "--csv="},
		{"--output-dir", dir, "--output-format", "csv", "--html", file},
		{"--output-dir", dir, "--output-format", "csv", "--xlsx", file},
	} {
		_, msg := run(t, "", 2, append(base, args...)...)
		if !json.Valid([]byte(msg)) || strings.Contains(msg, "private") {
			t.Fatal(msg)
		}
	}
	for _, path := range []string{file, filepath.Join(dir, "private-missing")} {
		_, msg := run(t, "", 1, append(base, "--output-dir", path, "--output-format", "csv")...)
		if !json.Valid([]byte(msg)) || strings.Contains(msg, "private") || !strings.Contains(msg, "--output-dir") {
			t.Fatal(msg)
		}
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
		t.Fatal(entries, err)
	}
	if data, err := os.ReadFile(file); err != nil || string(data) != "keep" {
		t.Fatal("changed existing destination", err)
	}
}

func TestReportDirectoryConcurrentRuns(t *testing.T) {
	isolatedCLI(t)
	saveReportSQL(t, "weekly", "SELECT {{note:text}} AS label")
	dir := t.TempDir()
	args := []string{"--demo", "report", "run", "weekly", "--output-dir", dir, "--param", "note=private-note",
		"--output-format", "xlsx", "--output-format", "html", "--output-format", "csv", "--json"}
	seen := map[string]bool{}
	check := func(out string) {
		t.Helper()
		var got export.Summary
		if err := json.Unmarshal([]byte(out), &got); err != nil || got.RowCount != 1 || got.Truncated ||
			len(got.Files) != 3 || strings.Contains(out, "private-note") {
			t.Fatal(out)
		}
		base := strings.TrimSuffix(got.Files[0], ".csv")
		if seen[base] || !strings.HasPrefix(base, filepath.Join(dir, "weekly-")) ||
			!slices.Equal(got.Files, []string{base + ".csv", base + ".html", base + ".xlsx"}) {
			t.Fatal(got.Files)
		}
		seen[base] = true
		for _, path := range got.Files {
			info, err := os.Stat(path)
			if err != nil || info.Size() == 0 || runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
				t.Fatal(path, info, err)
			}
		}
	}
	for range 2 {
		out, _ := run(t, "", 0, args...)
		check(out)
	}
	var results [6]struct {
		code        int
		out, stderr bytes.Buffer
	}
	var wg sync.WaitGroup
	for i := range results {
		wg.Go(func() {
			r := &results[i]
			r.code = Run(t.Context(), "test", args, strings.NewReader(""), &r.out, &r.stderr)
		})
	}
	wg.Wait()
	for _, r := range results {
		if r.code != 0 || r.stderr.Len() != 0 {
			t.Fatal(r.code, r.stderr.String())
		}
		check(r.out.String())
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 3*len(seen) {
		t.Fatal(entries, err)
	}
}

func TestReportDirectoryRollback(t *testing.T) {
	isolatedCLI(t)
	// The first batch is already written when the final row exceeds XLSX's cell limit.
	saveReportSQL(t, "orders", `WITH RECURSIVE seq(n) AS (SELECT 1 UNION ALL SELECT n+1 FROM seq WHERE n < 257)
		SELECT CASE WHEN n = 257 THEN hex(zeroblob(16384)) ELSE {{note:text}} END AS label FROM seq`)
	dir := t.TempDir()
	args := []string{"--demo", "report", "run", "orders", "--output-dir", dir, "--param", "note=private",
		"--output-format", "csv", "--output-format", "html", "--output-format", "xlsx", "--json"}
	out, _ := run(t, "", 0, append(args, "--limit", "256")...)
	var saved export.Summary
	if err := json.Unmarshal([]byte(out), &saved); err != nil || len(saved.Files) != 3 || saved.RowCount != 256 || !saved.Truncated {
		t.Fatal(out)
	}
	_, msg := run(t, "", 1, args...)
	if !json.Valid([]byte(msg)) || strings.Contains(msg, "private") {
		t.Fatal(msg)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != len(saved.Files) {
		t.Fatal(entries, err)
	}
	for _, entry := range entries {
		if !slices.Contains(saved.Files, filepath.Join(dir, entry.Name())) {
			t.Fatalf("unexpected partial file %q", entry.Name())
		}
	}
}

func TestReportDirectoryChart(t *testing.T) {
	isolatedCLI(t)
	saveReportSQL(t, "daily", "SELECT id, total FROM orders ORDER BY id")
	dir := t.TempDir()
	theme := filepath.Join(t.TempDir(), "theme.json")
	if err := os.WriteFile(theme, []byte(`{"version":1,"brand":"Acme"}`), 0600); err != nil {
		t.Fatal(err)
	}
	args := []string{"--demo", "report", "run", "daily", "--report-theme", theme, "--chart", "bar", "--x", "id", "--y", "total", "--json", "--output-dir", dir, "--output-format"}
	run(t, "", 2, append(args, "csv")...)
	out, _ := run(t, "", 0, append(args, "html")...)
	var got export.Summary
	if err := json.Unmarshal([]byte(out), &got); err != nil || len(got.Files) != 1 {
		t.Fatal(out, err)
	}
	html, err := os.ReadFile(got.Files[0])
	if err != nil || !bytes.Contains(html, []byte("<svg")) || !bytes.Contains(html, []byte("Acme")) {
		t.Fatal("expected HTML chart", err)
	}
}

func TestPreviewRejectsSavedOutputOptions(t *testing.T) {
	isolatedCLI(t)
	saveReportSQL(t, "sales", "SELECT id FROM orders")
	for _, args := range [][]string{{"--chart", "auto"}, {"--output-dir", t.TempDir(), "--output-format", "html"}} {
		run(t, "", 2, append([]string{"--demo", "report", "preview", "sales"}, args...)...)
	}
}

func TestReportDirectoryPDFAndParquet(t *testing.T) {
	isolatedCLI(t)
	saveReportSQL(t, "daily", "SELECT id, total FROM orders ORDER BY id")
	out, _ := run(t, "", 0, "--demo", "report", "run", "daily", "--json", "--output-dir", t.TempDir(), "--output-format", "pdf", "--output-format", "parquet", "--title", "Sales")
	var got export.Summary
	if err := json.Unmarshal([]byte(out), &got); err != nil || len(got.Files) != 2 {
		t.Fatal(out, err)
	}
	pdf, err := os.ReadFile(got.Files[0])
	if err != nil || !bytes.HasPrefix(pdf, []byte("%PDF-")) {
		t.Fatal("expected PDF", err)
	}

	parquet, err := os.ReadFile(got.Files[1])
	if err != nil || !bytes.HasPrefix(parquet, []byte("PAR1")) {
		t.Fatal("expected Parquet", err)
	}
}
