package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lealencar/lazydb/internal/export"
)

func TestMaskRender(t *testing.T) {
	isolatedCLI(t)
	input := `{"columns":["ID","CPF","email","Email"],"rows":[["7","private-cpf","private-a","private-b"],["8","",null,"NULL"]],"truncated":true}`
	for _, format := range []string{"json", "table"} {
		out, _ := run(t, input, 0, "render", "--format", format, "--mask", "cpf, email", "--mask", "CPF")
		if strings.Contains(out, "private") || strings.Count(out, "[REDACTED]") != 5 || !strings.Contains(out, "truncated") {
			t.Fatal("masking did not cover all non-NULL values")
		}
		if format == "json" && !strings.Contains(out, `["8","[REDACTED]",null,"[REDACTED]"]`) {
			t.Fatal("lost NULL")
		}
	}
	dir := t.TempDir()
	csv, html := filepath.Join(dir, "x.csv"), filepath.Join(dir, "x.html")
	out, _ := run(t, input, 0, "render", "--csv", csv, "--html", html, "--mask", "email,cpf", "--mask", "CPF", "--json")
	var receipt export.Summary
	if err := json.Unmarshal([]byte(out), &receipt); err != nil || receipt.RowCount != 2 || !receipt.Truncated ||
		receipt.Metadata == nil || !slices.Equal(receipt.Metadata.MaskedColumns, []int{1, 2, 3}) ||
		strings.Contains(out, "private-") || strings.Contains(strings.ToLower(out), "email") {
		t.Fatal("unexpected receipt", out)
	}
	for _, path := range []string{csv, html} {
		data, err := os.ReadFile(path)
		if err != nil || strings.Contains(string(data), "private") || strings.Count(string(data), "[REDACTED]") != 5 {
			t.Fatal("unmasked snapshot", err)
		}
	}
}

func TestMaskedChartReceipt(t *testing.T) {
	isolatedCLI(t)
	dir := t.TempDir()
	csv, html := filepath.Join(dir, "chart.csv"), filepath.Join(dir, "chart.html")
	out, _ := run(t, "SELECT 'private' AS secret, id AS n FROM orders ORDER BY id", 0,
		"--demo", "report", "--chart", "bar", "--x", "secret", "--y", "n", "--mask", "secret", "--csv", csv, "--html", html, "--json")
	var receipt export.Summary
	if err := json.Unmarshal([]byte(out), &receipt); err != nil || receipt.Metadata == nil ||
		receipt.Metadata.Limit != defaultLimit || receipt.Metadata.Completeness != "complete" ||
		!slices.Equal(receipt.Metadata.MaskedColumns, []int{0}) || strings.Contains(out, "secret") {
		t.Fatal(out)
	}
	for _, path := range []string{csv, html} {
		data, err := os.ReadFile(path)
		if err != nil || strings.Contains(string(data), "private") || strings.Count(string(data), "[REDACTED]") < 7 {
			t.Fatal("unmasked chart output", err)
		}
	}
}

func TestMaskConnectedReport(t *testing.T) {
	isolatedCLI(t)
	dir := t.TempDir()
	csv, html := filepath.Join(dir, "x.csv"), filepath.Join(dir, "x.html")
	const sql = "SELECT 'private-name' AS name, 'private-name' AS name, id FROM orders ORDER BY id"
	out, _ := run(t, sql, 0, "--demo", "report", "--mask", "name", "--csv", csv, "--html", html, "--limit", "3", "--json")
	if strings.Contains(out, "private-name") || !strings.Contains(out, `"truncated":true`) {
		t.Fatal("unexpected receipt")
	}
	for _, path := range []string{csv, html} {
		data, err := os.ReadFile(path)
		if err != nil || strings.Contains(string(data), "private") || strings.Count(string(data), "[REDACTED]") != 6 || !strings.Contains(string(data), "102") {
			t.Fatal("missing masking or plain column", err)
		}
	}
}

func TestMaskFailsClosed(t *testing.T) {
	isolatedCLI(t)
	for _, args := range [][]string{
		{"render", "--mask", ""}, {"render", "--mask", "foo, "}, {"render", "--mask", "foo", "--mask", ",bar"},
		{"--demo", "query", "--mask", "foo"}, {"--mask", "foo", "connections"}, {"report", "--mask", "", "--csv", "file"},
	} {
		run(t, "", 2, append(args, "--json")...)
	}
	data := `[{"email":"private-data"}]`
	_, err := run(t, data, 1, "render", "--mask", "email,private-alias", "--json")
	if !json.Valid([]byte(err)) || strings.Contains(err, "private") || !strings.Contains(err, "entry 2") {
		t.Fatal("unsafe or imprecise error")
	}
	_, err = run(t, "SELECT 'private-data' AS email WHERE 0", 1, "--demo", "report", "--mask", "private-alias", "--csv", filepath.Join(t.TempDir(), "x.csv"), "--json")
	if strings.Contains(err, "private") {
		t.Fatal("unsafe error")
	}
}
