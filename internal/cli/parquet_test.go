package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lealencar/lazydb/internal/export"
)

func TestParquetRenderInputs(t *testing.T) {
	isolatedCLI(t)
	for _, tc := range []struct {
		format, input string
		truncated     bool
	}{
		{"json", `[{"id":"0007","n":12345678901234567890.3400}]`, false},
		{"json", `{"columns":["id","n"],"rows":[["0007","12345678901234567890.3400"]],"truncated":true}`, true},
		{"jsonl", `{"id":"0007","n":12345678901234567890.3400}
{"n":0,"id":"unused"}`, true},
		{"csv", "id,n\n0007,12345678901234567890.3400\n", false},
	} {
		path := filepath.Join(t.TempDir(), "data.parquet")
		out, _ := run(t, tc.input, 0, "render", "--input", tc.format, "--parquet", path, "--limit", "1", "--json")
		var got export.Summary
		if json.Unmarshal([]byte(out), &got) != nil || got.RowCount != 1 || got.Truncated != tc.truncated || !slices.Equal(got.Files, []string{path}) {
			t.Fatalf("%s receipt: %s", tc.format, out)
		}
		data, err := os.ReadFile(path)
		if err != nil || !bytes.Contains(data, []byte("0007")) || !bytes.Contains(data, []byte("12345678901234567890.3400")) || bytes.Contains(data, []byte("unused")) {
			t.Fatalf("%s data: %v", tc.format, err)
		}
	}
	path := filepath.Join(t.TempDir(), "all.parquet")
	out, _ := run(t, strings.Repeat("{\"id\":1}\n", 201), 0, "render", "--input", "jsonl", "--parquet", path, "--format", "table")
	if !strings.HasPrefix(out, "201 rows · complete\n") || !strings.Contains(out, path) {
		t.Fatal(out)
	}
}

func TestParquetSavedReport(t *testing.T) {
	isolatedCLI(t)
	saveReportSQL(t, "test", "SELECT {{p:text}} AS label, {{id:int}} AS id")
	path := filepath.Join(t.TempDir(), "bound.parquet")
	out, _ := run(t, "", 0, "--demo", "report", "run", "test", "--param", "p=private-value", "--param", "id=9007199254740993",
		"--parquet", path, "--mask", "label", "--json")
	data, err := os.ReadFile(path)
	if err != nil || strings.Contains(out, "private-value") || bytes.Contains(data, []byte("private-value")) ||
		!bytes.Contains(data, []byte("[REDACTED]")) || !bytes.Contains(data, []byte("9007199254740993")) {
		t.Fatalf("masked saved report: %s, %v", out, err)
	}
}

func TestParquetDiscovery(t *testing.T) {
	out, _ := run(t, "", 0, "--help", "--json")
	var guide struct {
		Flags          map[string]any
		Report, Render struct{ Outputs []string }
	}
	if json.Unmarshal([]byte(out), &guide) != nil || guide.Flags["parquet"] == nil ||
		!slices.Contains(guide.Report.Outputs, "--parquet") || !slices.Contains(guide.Render.Outputs, "--parquet") {
		t.Fatal("missing --parquet guide")
	}
	for _, shell := range []string{"bash", "zsh", "fish"} {
		script, err := completion(shell)
		want := "$pending == --parquet"
		if shell == "fish" {
			want = "-l parquet -r -F"
		}
		if err != nil || !strings.Contains(script, want) {
			t.Fatalf("missing %s Parquet path completion: %v", shell, err)
		}
	}
}
