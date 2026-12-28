package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/export"
	"github.com/lealencar/lazydb/internal/mcpserver"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func reportGrantArgs(dir string) []string {
	return []string{"grants", "create", "--conn", "reader", "--task", "ticket-42", "--ttl", "10m",
		"--report", "orders", "--output-dir", dir, "--output-format", "csv", "--mask", "private_label"}
}

func grantOutputDir(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "private_output")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestReportGrantCLI(t *testing.T) {
	isolatedCLI(t)
	dir, log := grantOutputDir(t), filepath.Join(t.TempDir(), "audit")
	t.Setenv("LAZYDB_AUDIT_DIR", log)
	t.Setenv("REPORT_GRANT_DEMO", db.DemoDSN)
	var c config.Connection
	if err := json.Unmarshal([]byte(`{"name":"reader","env":"REPORT_GRANT_DEMO","required_report_masks":{"Orders":["customer_id"]}}`), &c); err != nil {
		t.Fatal(err)
	}
	if err := config.Save(&config.Config{Connections: []config.Connection{c}}); err != nil {
		t.Fatal(err)
	}
	saveReportSQL(t, "orders", "SELECT id, customer_id, {{private_parameter:text}} AS private_label FROM orders WHERE id >= {{minimum:int}} ORDER BY id")
	checkPublic := func(text string) {
		t.Helper()
		for _, private := range []string{"private_", "customer_id", "minimum", "SELECT", "REPORT_GRANT_DEMO", "scope_hash", "directory_id"} {
			if strings.Contains(text, private) {
				t.Fatal("private report detail in public metadata")
			}
		}
	}
	form := readCommandHelp(t, "grants create").Forms[0]
	if !slices.Equal(form.ExactlyOne, []string{"tool", "report"}) || form.Flags["tool"].Required ||
		!slices.Equal(form.Flags["report"].Requires, []string{"output-dir", "output-format", "mask"}) ||
		!slices.Equal(form.Flags["output-format"].Enum, []string{"csv", "html", "xlsx"}) ||
		!form.Flags["output-format"].Repeatable || !form.Flags["mask"].Repeatable || form.Flags["param"] != nil {
		t.Fatal("incomplete report grant discovery")
	}
	out, _ := run(t, "", 0, append(reportGrantArgs(dir), "--output-format", "html", "--limit", "2", "--max-bytes", "65536", "--json")...)
	checkPublic(out)
	checkHelpSchema(t, form.Result, out, true)
	var result struct{ Grant mcpserver.Grant }
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		t.Fatal(err)
	}
	g := result.Grant
	if g.ID == "" || g.Report != "orders" || !slices.Equal(g.Formats, []string{"csv", "html"}) ||
		!slices.Equal(g.Tools, []string{"run_report"}) || g.MaxRows != 2 || g.MaxBytes != 65536 {
		t.Fatal("wrong report grant")
	}
	for _, format := range []string{"table", "json"} {
		out, _ := run(t, "", 0, "grants", "list", "--format", format)
		checkPublic(out)
		if !strings.Contains(out, "orders") || !strings.Contains(out, "csv") {
			t.Fatal("missing report scope")
		}
		if format == "json" {
			checkHelpSchema(t, readCommandHelp(t, "grants list").Forms[0].Result, out, true)
		}
	}
	s := liveGrantCLI(t, g.ID)
	list, err := s.ListTools(t.Context(), nil)
	if err != nil || len(list.Tools) != 1 || list.Tools[0].Name != "run_report" || list.Tools[0].Annotations.ReadOnlyHint {
		t.Fatal("wrong report tool set")
	}
	discovery, err := json.Marshal(list)
	if err != nil || !bytes.Contains(discovery, []byte(`"enum":["orders"]`)) || bytes.Contains(discovery, []byte("describe_report")) {
		t.Fatal("wrong report input schema")
	}
	checkPublic(string(discovery))
	args := &mcp.CallToolParams{Name: "run_report", Arguments: map[string]any{"name": "orders", "params": []string{"minimum=102", "private_parameter=private_value"}}}
	r, err := s.CallTool(t.Context(), args)
	if err != nil || r.IsError || len(r.Content) != 1 {
		t.Fatal("report execution failed")
	}
	raw, err := json.Marshal(r.StructuredContent)
	if err != nil || string(raw) != r.Content[0].(*mcp.TextContent).Text {
		t.Fatal("inconsistent receipt")
	}
	checkPublic(string(raw))
	var receipt export.Summary
	if json.Unmarshal(raw, &receipt) != nil || len(receipt.Files) != 2 || receipt.RowCount != 2 || !receipt.Truncated ||
		receipt.Metadata == nil || receipt.Metadata.Completeness != "incomplete" || receipt.Metadata.Limit != 2 ||
		receipt.Metadata.MaxBytes != 65536 || !slices.Equal(receipt.Metadata.MaskedColumns, []int{1, 2}) {
		t.Fatal("wrong report metadata")
	}
	for i, name := range receipt.Files {
		if filepath.Base(name) != name || filepath.Ext(name) != "."+g.Formats[i] {
			t.Fatal("expected server-generated file ID")
		}
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || bytes.Contains(data, []byte("private_value")) || bytes.Count(data, []byte("[REDACTED]")) != 4 {
			t.Fatal("missing file or missing grant/profile masks")
		}
	}
	out, _ = run(t, "", 0, "grants", "revoke", g.ID, "--json")
	checkPublic(out)
	checkHelpSchema(t, readCommandHelp(t, "grants revoke").Forms[0].Result, out, true)
	r, err = s.CallTool(t.Context(), args)
	if err != nil || !r.IsError || r.StructuredContent != nil {
		t.Fatal("accepted cached call after revocation")
	}
	audit, err := os.ReadFile(filepath.Join(log, "audit.jsonl"))
	if err != nil || !bytes.Contains(audit, []byte(`"action":"run_report"`)) || bytes.Contains(audit, []byte(g.ID)) ||
		bytes.Contains(audit, []byte(receipt.Files[0])) || bytes.Contains(audit, []byte("orders")) {
		t.Fatal("missing or unsafe audit")
	}
	checkPublic(string(audit))
}

func TestReportGrantOffline(t *testing.T) {
	provider := fakeOP(t)
	dir := grantOutputDir(t)
	run(t, "", 0, "connections", "add", "reader", "--secret-ref", testSecretRef)
	saveReportSQL(t, "orders", "SELECT {{private_parameter:int}} AS private_label")
	out, _ := run(t, "", 0, append(reportGrantArgs(dir), "--limit", "1000000", "--max-bytes", "268435456")...)
	var result struct{ Grant mcpserver.Grant }
	if json.Unmarshal([]byte(out), &result) != nil || result.Grant.ID == "" {
		t.Fatal("could not issue offline grant")
	}
	id := result.Grant.ID
	path, _ := config.Path()
	record, err := os.ReadFile(filepath.Join(filepath.Dir(path), "grants", id+".json"))
	if err != nil || bytes.Contains(record, []byte("private_parameter")) || bytes.Contains(record, []byte("SELECT")) ||
		bytes.Contains(record, []byte(testSecretRef)) {
		t.Fatal("stored provider or template data")
	}
	saveReportSQL(t, "orders", "SELECT {{private_parameter:text}} AS private_label")
	_, msg := run(t, "", 2, "mcp", "--grant", id)
	if !strings.Contains(msg, "permission_denied") || strings.Contains(msg, "private_") {
		t.Fatal("invalid startup error")
	}
	run(t, "", 0, "grants", "list")
	run(t, "", 0, "grants", "revoke", id)
	if _, err := os.Stat(provider); !os.IsNotExist(err) {
		t.Fatal("offline management or rejected startup contacted the provider")
	}
}

func TestReportGrantInvalidCLI(t *testing.T) {
	isolatedCLI(t)
	run(t, "", 0, "connections", "add", "reader", "--env", "REPORT_GRANT_DEMO")
	run(t, "", 0, "connections", "add", "prod", "--env", "REPORT_GRANT_DEMO", "--production")
	saveReportSQL(t, "orders", "SELECT 1 AS private_label")
	saveReportSQL(t, "bad", "DELETE FROM orders")
	dir := grantOutputDir(t)
	base := reportGrantArgs(dir)
	reject := func(code int, args []string) {
		t.Helper()
		_, msg := run(t, "", code, args...)
		if !json.Valid([]byte(msg)) || strings.Contains(msg, "private_") {
			t.Fatal("unsafe error")
		}
	}
	for i := 8; i < len(base); i += 2 {
		reject(2, slices.Concat(base[:i], base[i+2:]))
	}
	for _, flags := range [][]string{
		{"--tool", "query"}, {"--tool", "run_report"}, {"--report", "orders"}, {"--output-format", "csv"},
		{"--output-format", "parquet"}, {"--mask", ""}, {"--limit", "0"}, {"--limit", "1000001"}, {"--max-bytes", "268435457"},
		{"--param", "private_value"}, {"--csv", "private_value"}, {"-f", "private_value"}, {"--dsn", "private_value"},
		{"--policy", "private_value"}, {"--demo"}, {"--preset", "private_value"}, {"--grant", "private_value"},
	} {
		reject(2, slices.Concat(base, flags))
	}
	for _, tc := range []struct {
		index int
		value string
		code  int
	}{
		{3, "prod", 1}, {3, "Reader", 1}, {9, "Orders", 2}, {9, "bad", 2}, {9, "../private_value", 2},
		{11, "private_value", 2}, {11, filepath.Join(dir, "missing"), 2}, {13, "pdf", 2}, {15, "x,", 2},
	} {
		args := slices.Clone(base)
		args[tc.index] = tc.value
		reject(tc.code, args)
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(dir, 0755); err != nil {
			t.Fatal(err)
		}
		reject(2, base)
	}
	reject(2, slices.Concat(base[:8], []string{"--tool", "query", "--mask", "private_value"}))
	reject(2, []string{"mcp", "--grant", "private_value", "--report", "orders"})
	if out, _ := run(t, "", 0, "grants", "list"); out != "{\"grants\":[]}\n" {
		t.Fatal("invalid grant was persisted")
	}
}
