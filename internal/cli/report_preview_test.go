package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
)

func TestReportPreviewValidation(t *testing.T) {
	isolatedCLI(t)
	t.Chdir(t.TempDir())
	// Even a usable fallback URL must not make a preview implicit.
	t.Setenv("LAZYDB_DSN", db.DemoDSN)
	saveReportSQL(t, "sales", "SELECT {{n:int}} AS amount")
	saveReportSQL(t, "fixed", "SELECT 1 AS amount")
	run(t, "", 2, "report", "preview", "sales", "--param", "n=1")
	run(t, "", 2, "--demo", "report", "preview", "sales", "--param", "n=1", "--format", "csv")
	path, err := config.Path()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("private invalid config"), 0600); err != nil {
		t.Fatal(err)
	}
	base := []string{"--json", "--conn", "client", "report", "preview"}
	for _, args := range [][]string{
		{}, {"sales"}, {"sales", "--param", "n=private"}, {"sales", "--param", "private=1"},
		{"sales", "--param", "n=1", "--param", "n=2"}, {"../private", "--param", "n=1"},
		{"fixed", "extra"}, {"fixed", "--demo"}, {"fixed", "--conn", "private"}, {"fixed", "--limit", "1", "--limit", "2"},
		{"fixed", "--limit", "0"}, {"fixed", "--limit", "101"}, {"fixed", "--timeout", "0s"}, {"fixed", "--mask", ""},
		{"fixed", "--file", "-"}, {"fixed", "--csv", "private"}, {"fixed", "--html", "private"},
		{"fixed", "--xlsx", "private"}, {"fixed", "--title", "private"},
	} {
		_, msg := run(t, "", 2, slices.Concat(base, args)...)
		if !json.Valid([]byte(msg)) || strings.Contains(msg, "private") {
			t.Fatal(msg)
		}
	}
	_, msg := run(t, "", 1, append(base, "sales", "--param", "n=1")...)
	if !strings.Contains(msg, "target") || strings.Contains(msg, "private") {
		t.Fatal(msg)
	}
}

func TestReportPreviewBounds(t *testing.T) {
	isolatedCLI(t)
	saveReportSQL(t, "series", `WITH RECURSIVE seq(n) AS (SELECT 1 UNION ALL SELECT n+1 FROM seq WHERE n < 101)
		SELECT n FROM seq ORDER BY n`)
	args := []string{"--demo", "report", "preview", "series", "--json"}
	for _, tc := range []struct {
		flags []string
		count int
	}{{nil, 20}, {[]string{"--limit", "100"}, 100}} {
		out, _ := run(t, "", 0, slices.Concat(args, tc.flags)...)
		var sample struct {
			RowCount  int `json:"row_count"`
			Rows      [][]string
			Truncated bool
		}
		if err := json.Unmarshal([]byte(out), &sample); err != nil || !sample.Truncated || sample.RowCount != tc.count || len(sample.Rows) != tc.count {
			t.Fatal(out)
		}
	}
	out, _ := run(t, "", 0, "--help", "--json")
	for _, field := range []string{`"report preview"`, `"preview":{`, `"default_limit":20,`, `"max_limit":100`, `"explicit_target":true`} {
		if !strings.Contains(out, field) {
			t.Errorf("missing preview help %s", field)
		}
	}
}

func TestReportPreviewEmpty(t *testing.T) {
	isolatedCLI(t)
	saveReportSQL(t, "empty", "SELECT id, status FROM orders WHERE 0")
	args := []string{"--demo", "report", "preview", "empty", "--json", "--mask", "status"}
	out, _ := run(t, "", 0, args...)
	if strings.TrimSpace(out) != `{"columns":["id","status"],"row_count":0,"rows":[],"truncated":false}` {
		t.Fatal(out)
	}
	_, msg := run(t, "", 1, append(args, "--mask", "private-alias")...)
	if !json.Valid([]byte(msg)) || !strings.Contains(msg, "entry 2") || strings.Contains(msg, "private") {
		t.Fatal(msg)
	}
}

func TestReportPreviewBatches(t *testing.T) {
	isolatedCLI(t)
	// Each payload fills a whole stream batch. A later error must still
	// suppress all output, even after the first row has been masked.
	const first = "SELECT 1 AS id, hex(zeroblob(524288)) AS payload UNION ALL "
	saveReportSQL(t, "wide", first+"SELECT 2, NULL UNION ALL SELECT 3, 'private'")
	args := []string{"--demo", "report", "preview", "wide", "--mask", "payload", "--limit", "2", "--json"}
	out, _ := run(t, "", 0, args...)
	if strings.TrimSpace(out) != `{"columns":["id","payload"],"row_count":2,"rows":[["1","[REDACTED]"],["2",null]],"truncated":true}` {
		t.Fatal("incorrect preview across batches")
	}
	saveReportSQL(t, "wide", first+"SELECT 2, abs(-9223372036854775808)")
	run(t, "", 1, args...)
}

func TestReportPreviewReadOnlyAndCancellation(t *testing.T) {
	isolatedCLI(t)
	args := []string{"--demo", "report", "preview", "test", "--param", "p=private-value", "--json"}
	for _, sql := range []string{
		"DELETE FROM orders WHERE status = {{p:text}}",
		"SELECT {{p:text}}; SELECT 2",
		"SELECT {{p:text}} FROM private_table",
	} {
		saveReportSQL(t, "test", sql)
		_, msg := run(t, "", 1, args...)
		if !json.Valid([]byte(msg)) || strings.Contains(msg, "private") || strings.Contains(msg, "SELECT") {
			t.Fatal(msg)
		}
	}
	saveReportSQL(t, "test", "SELECT {{p:text}} AS label")
	_, msg := run(t, "", 1, append(args, "--timeout", "1ns")...)
	if !strings.Contains(msg, "deadline exceeded") || strings.Contains(msg, "private") {
		t.Fatal(msg)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var out, stderr bytes.Buffer
	if code := Run(ctx, "test", args, strings.NewReader(""), &out, &stderr); code != 1 || out.Len() != 0 ||
		!json.Valid(stderr.Bytes()) || !strings.Contains(stderr.String(), "canceled") || strings.Contains(stderr.String(), "private") {
		t.Fatal(code, out.String(), stderr.String())
	}
}
