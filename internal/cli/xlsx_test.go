package cli

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lealencar/lazydb/internal/export"
)

func TestXLSXRenderInputs(t *testing.T) {
	isolatedCLI(t)
	for _, tc := range []struct {
		format, input string
		truncated     bool
	}{
		{"json", `[{"id":"0007","amount":12345678901234567890}]`, false},
		{"json", `{"columns":["id","amount"],"rows":[["0007","12345678901234567890"]],"truncated":true}`, true},
		{"jsonl", `{"id":"0007","amount":12345678901234567890}
{"amount":7,"id":"hidden"}`, true},
		{"csv", "id,amount\n0007,12345678901234567890\n", false},
	} {
		path := filepath.Join(t.TempDir(), "data.xlsx")
		out, _ := run(t, tc.input, 0, "render", "--input", tc.format, "--xlsx", path, "--json", "--limit", "1")
		var got export.Summary
		if err := json.Unmarshal([]byte(out), &got); err != nil || got.RowCount != 1 || got.Truncated != tc.truncated ||
			!slices.Equal(got.Files, []string{path}) || strings.Contains(out, "12345678901234567890") {
			t.Fatalf("%s: unexpected receipt: %s", tc.format, out)
		}
		z, err := zip.OpenReader(path)
		if err != nil {
			t.Fatal(err)
		}
		sheet, err := fs.ReadFile(z, "xl/worksheets/sheet1.xml")
		z.Close()
		if err != nil || !bytes.Contains(sheet, []byte(">0007</t>")) || !bytes.Contains(sheet, []byte(">12345678901234567890</t>")) || bytes.Contains(sheet, []byte("hidden")) {
			t.Fatalf("%s: wrong workbook data, %v", tc.format, err)
		}
	}
}

func TestXLSXReceiptsAndValidation(t *testing.T) {
	isolatedCLI(t)
	dir := t.TempDir()
	xlsx, csv, html := filepath.Join(dir, "rows.xlsx"), filepath.Join(dir, "rows.csv"), filepath.Join(dir, "rows.html")
	for _, args := range [][]string{
		{"query", "--demo", "SELECT 1", "--xlsx", xlsx},
		{"render", "--xlsx", "-"}, {"render", "--xlsx", "", "--html", html},
		{"render", "--xlsx", xlsx, "--title", "no HTML"},
		{"render", "--xlsx", xlsx, "--csv", xlsx},
		{"report", "--demo", "SELECT 1", "--xlsx", xlsx, "--html", xlsx},
		{"report", "--demo", "SELECT 1", "--xlsx", ""},
	} {
		_, stderr := run(t, `[{"a":"test"}]`, 2, append(args, "--json")...)
		if !json.Valid([]byte(stderr)) {
			t.Fatalf("invalid error for %v: %s", args, stderr)
		}
	}
	_, stderr := run(t, `[{"v":"private`+strings.Repeat("a", 32768)+`"}]`, 1, "render", "--csv", csv, "--html", html, "--xlsx", xlsx, "--json")
	if !json.Valid([]byte(stderr)) || !strings.Contains(stderr, "A2") || strings.Contains(stderr, "private") {
		t.Fatalf("expected XLSX cell location without the value: %.100s", stderr)
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
		t.Fatalf("partial output: %v, %v", files, err)
	}

	out, _ := run(t, "SELECT id FROM orders ORDER BY id", 0, "--demo", "report", "--xlsx", xlsx, "--limit", "2", "--format", "table")
	if !strings.Contains(out, "2 rows · truncated by --limit") || !strings.Contains(out, xlsx) {
		t.Fatal(out)
	}
	run(t, "SELECT 1", 1, "--demo", "report", "--xlsx", xlsx, "--html", html, "--csv", csv, "--json")
	empty := filepath.Join(dir, "empty.xlsx")
	out, _ = run(t, "SELECT id FROM orders WHERE 0", 0, "--demo", "report", "--xlsx", empty, "--json")
	var got export.Summary
	if err := json.Unmarshal([]byte(out), &got); err != nil || got.RowCount != 0 || got.Truncated || !slices.Equal(got.Files, []string{empty}) {
		t.Fatalf("unexpected empty report receipt: %s", out)
	}
	xlsx = filepath.Join(dir, "offline.xlsx")
	out, _ = run(t, strings.Repeat("{\"n\":1}\n", 201), 0, "render", "--input", "jsonl", "--xlsx", xlsx, "--html", html, "--csv", csv, "--json")
	if err := json.Unmarshal([]byte(out), &got); err != nil || got.RowCount != 201 || got.Truncated || !slices.Equal(got.Files, []string{csv, html, xlsx}) {
		t.Fatalf("unexpected multi-file receipt: %s", out)
	}
}

func TestXLSXDiscovery(t *testing.T) {
	out, _ := run(t, "", 0, "--help", "--json")
	var guide struct {
		Flags          map[string]any
		Report, Render struct{ Outputs []string }
	}
	if err := json.Unmarshal([]byte(out), &guide); err != nil || guide.Flags["xlsx"] == nil ||
		!slices.Contains(guide.Report.Outputs, "--xlsx") || !slices.Contains(guide.Render.Outputs, "--xlsx") {
		t.Fatal("missing --xlsx in guide", err)
	}
	for _, shell := range []string{"bash", "zsh", "fish"} {
		script, err := completion(shell)
		want := "$pending == --xlsx"
		if shell == "fish" {
			want = "-l xlsx -r -F"
		}
		if err != nil || !strings.Contains(script, want) {
			t.Fatalf("missing %s path completion for XLSX: %v", shell, err)
		}
	}
}
