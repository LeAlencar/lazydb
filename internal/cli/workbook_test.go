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

func TestWorkbookMasksAndMixedInputs(t *testing.T) {
	dir := t.TempDir()
	for name, raw := range map[string]string{
		"plan.toml": `[[sheets]]
name = "One"
file = "a.jsonl"
input = "jsonl"
mask = ["token"]
types = { email = "date", token = "number" }
[[sheets]]
name = "Two"
file = "b.csv"
input = "csv"
mask = ["contact"]`,
		"a.jsonl": `{"email":"private","token":"private","id":"0001"}
{"token":null,"email":"private","id":"0002"}`,
		"b.csv": "Email,EMAIL,contact,id\nprivate,private,private,0003\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(dir, "report.xlsx")
	run(t, "", 0, "workbook", "-f", filepath.Join(dir, "plan.toml"), "--xlsx", path, "--mask", " email ", "--json")
	z, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	for _, f := range z.File {
		raw, err := fs.ReadFile(z, f.Name)
		if err != nil || bytes.Contains(raw, []byte("private")) {
			t.Fatalf("unexpected workbook part %s: %v", f.Name, err)
		}
		if strings.HasPrefix(f.Name, "xl/worksheets/") && bytes.Count(raw, []byte("[REDACTED]")) != 3 {
			t.Fatalf("unexpected mask count in %s", f.Name)
		}
	}
}

func TestWorkbookPlanAndFlagValidation(t *testing.T) {
	dir := t.TempDir()
	plan, out := filepath.Join(dir, "plan.toml"), filepath.Join(dir, "new.xlsx")
	flags := []string{"workbook", "--json", "-f", plan, "--xlsx", out}
	for _, extra := range [][]string{
		{"--demo"}, {"--conn", "test"}, {"--timeout", "5s"}, {"--limit", "10"}, {"--input", "csv"},
		{"--html", "other"}, {"--csv", "other"}, {"--title", "other"}, {"--interactive"}, {"SQL"},
		{"--file", plan}, {"--xlsx", out}, {"--format", "csv"},
	} {
		run(t, "", 2, append(flags, extra...)...)
	}
	run(t, "", 2, "workbook", "-f", plan)
	run(t, "", 2, "workbook", "-f", "-", "--xlsx", out)
	run(t, "", 2, "workbook", "-f", plan, "--xlsx", "-")
	run(t, "", 1, flags...)

	const valid = "[[sheets]]\nname = 'Data'\nfile = 'data.json'\n"
	for _, raw := range []string{
		"", strings.Repeat(" ", maxWorkbookPlan+1), valid + "mask = ['email']\nMask = []",
		valid + "mask = ['email']\nmask = []", valid + "input = 'other'", valid + "masks = ['private']",
		valid + "types = {a = 'private'", valid + "mask = ['']", "[[sheets]]\nname = 'X'",
		"[[sheets]]\nfile = '../private'", strings.Repeat(valid, export.MaxSheets+1),
	} {
		if err := os.WriteFile(plan, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		_, msg := run(t, "", 2, flags...)
		if !json.Valid([]byte(msg)) || strings.Contains(msg, "private") {
			t.Fatal(msg)
		}
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Fatal("invalid workbook plan created a file")
	}
}

func TestWorkbookRejectsMissingOrInvalidLaterInput(t *testing.T) {
	dir := t.TempDir()
	plan := filepath.Join(dir, "plan.toml")
	path := filepath.Join(dir, "new.xlsx")
	last := filepath.Join(dir, "second.csv")
	if err := os.WriteFile(plan, []byte(`[[sheets]]
name = "First"
file = "first.json"
[[sheets]]
name = "Second"
file = "second.csv"
input = "csv"`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "first.json"), []byte(`[{"id":"0001"}]`), 0600); err != nil {
		t.Fatal(err)
	}
	check := func(want string) {
		t.Helper()
		_, msg := run(t, "", 1, "workbook", "--file", plan, "--xlsx", path, "--json")
		if !json.Valid([]byte(msg)) || !strings.Contains(msg, "sheet 2") || !strings.Contains(msg, want) || strings.Contains(msg, "private") {
			t.Fatalf("unsafe or imprecise error: %s", msg)
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatal("partial workbook survived")
		}
	}
	check("regular input file")
	if err := os.WriteFile(last, []byte(strings.Repeat("private,", 256)+"last\n"), 0600); err != nil {
		t.Fatal(err)
	}
	check("256 columns")
	if err := os.Remove(last); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "outside.csv")
	if err := os.WriteFile(outside, []byte("id\nprivate\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if os.Symlink(outside, last) == nil {
		check("regular input file")
	}
}

func TestWorkbookDiscovery(t *testing.T) {
	out, _ := run(t, "", 0, "--help", "--json")
	var guide struct {
		Workbook struct {
			Offline              bool
			Types, Mask, Example string
			Outputs              []string
		}
	}
	err := json.Unmarshal([]byte(out), &guide)
	w := guide.Workbook
	if err != nil || !w.Offline || !strings.Contains(w.Example, "[[sheets]]") ||
		!strings.Contains(w.Types, "boolean") || !strings.Contains(w.Mask, "--mask") || !slices.Contains(w.Outputs, "--xlsx") {
		t.Error("missing workbook help", err)
	}
}
