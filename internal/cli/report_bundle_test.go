package cli

import (
	"os"
	"slices"
	"strings"
	"testing"
)

func TestReportBundleReview(t *testing.T) {
	for _, tc := range []struct {
		status, input, warning string
	}{
		{"unknown", `[{"n":1}]`, "Completeness unknown"},
		{"incomplete", `{"columns":["n"],"rows":[[1]],"truncated":true}`, "source supplied a partial result"},
		{"incomplete", `[{"n":1},{"n":2}]`, "stopped at its limit"},
	} {
		t.Run(tc.status, func(t *testing.T) {
			isolatedCLI(t)
			t.Chdir(t.TempDir())
			receipt, _ := run(t, tc.input, 0, "render", "--limit", "1", "--csv", "file.csv", "--json")
			if err := os.WriteFile("receipt.json", []byte(receipt), 0600); err != nil {
				t.Fatal(err)
			}
			base := []string{"report", "bundle", "--receipt", "receipt.json", "--include", "file.csv", "--zip", "reviewed.zip"}
			for _, status := range []string{"", "unknown", "incomplete"} {
				if status == tc.status {
					continue
				}
				args := slices.Clone(base)
				if status != "" {
					args = append(args, "--reviewed-status", status)
				}
				_, msg := run(t, "", 2, args...)
				checkErrorCode(t, msg, "invalid_input", "correct_input")
				if !strings.Contains(msg, "--reviewed-status "+tc.status) {
					t.Fatal("expected a matching review instruction", msg)
				}
			}
			out, _ := run(t, "", 0, append(base, "--reviewed-status", tc.status, "--format", "table")...)
			if !strings.Contains(out, tc.warning) || !strings.Contains(out, "1 row per file") || !strings.Contains(out, "None") {
				t.Fatal("missing warning or metadata", out)
			}
		})
	}
}

func TestReportBundleUsage(t *testing.T) {
	isolatedCLI(t)
	t.Chdir(t.TempDir())
	base := []string{"report", "bundle", "--receipt", "private.json", "--include", "private.csv", "--zip", "private.zip"}
	for _, extra := range [][]string{
		{"--conn", "private"}, {"--demo"}, {"--dsn", "private"}, {"--param", "x=private"}, {"--mask", "private"},
		{"--preset", "private"}, {"--dry-run"}, {"--report-theme", "private"}, {"--keep-receipts", "1"}, {"--csv", "private"},
		{"--receipt", "private"}, {"--zip", "private"}, {"--reviewed-status", "private"}, {"--reviewed-status="},
		{"--json", "--format", "table"}, {"--include="}, {"--private"}, {"private"},
	} {
		_, msg := run(t, "", 2, append(base, extra...)...)
		if strings.Contains(msg, "private") {
			t.Fatal("unsafe diagnostic", msg)
		}
		checkErrorCode(t, msg, "invalid_input", "correct_input")
	}
	_, msg := run(t, "", 2, append(base, "--format", "csv")...)
	if !strings.HasPrefix(msg, "lazydb: use report bundle") || strings.Contains(msg, "private") {
		t.Fatal("expected a safe human diagnostic for an unsupported output format", msg)
	}
	for _, args := range [][]string{
		{"report", "bundle"}, {"report", "bundle", "--zip", "new.zip", "--receipt", "r.json"},
		{"report", "bundle", "--include", "a.csv", "--receipt", "r.json"}, {"report", "bundle", "--zip", "a.zip", "--include", "a.csv"},
		{"--zip", "a.zip"}, {"render", "--include", "a.csv"}, {"report", "--receipt", "r.json"},
		{"query", "--reviewed-status", "unknown"},
	} {
		run(t, "", 2, args...)
	}
	if entries, err := os.ReadDir("."); err != nil || len(entries) != 0 {
		t.Fatal("unexpected files from invalid invocation")
	}
}
