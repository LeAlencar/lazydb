package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lealencar/lazydb/internal/mcpserver"
	"github.com/lealencar/lazydb/internal/receipts"
	"github.com/lealencar/lazydb/internal/testutil"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func deliveryList(t *testing.T, args ...string) []receipts.Entry {
	t.Helper()
	out, _ := run(t, "", 0, append([]string{"receipts", "list", "--json"}, args...)...)
	checkHelpSchema(t, readCommandHelp(t, "receipts list").Forms[0].Result, out, true)
	var page receipts.Page
	if json.Unmarshal([]byte(out), &page) != nil || strings.Contains(out, "private_") || strings.Contains(out, "event") || strings.Contains(out, "SELECT") || strings.Contains(out, "path") {
		t.Fatal(out)
	}
	return page.Receipts
}

func TestDeliveryHistoryZIP(t *testing.T) {
	reportMaskProfiles(t)
	t.Chdir(testutil.RealTempDir(t))
	saveReportSQL(t, "orders", "SELECT 'private_cell' AS email, 'private_tag' AS tag")
	base := []string{"report", "deliver", "orders", "--output-format=csv", "--output-format=html", "--json"}
	run(t, "", 0, append(base, "--conn=reader", "--zip=private_omit.zip")...)
	run(t, "", 1, append(base, "--conn=reader", "--zip=private_omit.zip", "--keep-receipts=5")...)
	run(t, "", 0, append(base, "--conn=reader", "--zip=private_plan.zip", "--keep-receipts=5", "--dry-run")...)
	run(t, "", 1, append(base, "--conn=reader", "--zip=private_fail.zip", "--keep-receipts=5", "--require-mask=1")...)
	var stdout brokenReceipt
	var stderr bytes.Buffer
	if code := Run(t.Context(), "test", append(base, "--conn=reader", "--zip=private_pipe.zip", "--keep-receipts=5"), nil, &stdout, &stderr); code != 1 || stdout.Len() == 0 {
		t.Fatal(code, stderr.String())
	}
	if _, err := os.Stat(receiptDir(t)); !os.IsNotExist(err) {
		t.Fatal("unexpected history")
	}
	var digest string
	for i, target := range []string{"acme/prod", "reader", "beta/prod"} {
		out, _ := run(t, "", 0, append(base, "--conn", target, fmt.Sprintf("--zip=private_%d.zip", i), "--keep-receipts=5")...)
		r, _ := readDeliveredZIP(t, out)
		digest = r.SHA256
	}
	t.Setenv("MASK_TEST_URL", "")
	if got := deliveryList(t); len(got) != 2 || got[0].Profile != "second" || !slices.Equal(got[0].Metadata.MaskedColumns, []int{1}) {
		t.Fatal(got)
	}
	got := deliveryList(t, "orders", "--conn=acme/prod", "--output-format=zip", "--output-format=csv", "--verification=verified", "--source=cli")
	if len(got) != 1 || got[0].Profile != "reader" || got[0].RowCount != 1 || !slices.Equal(got[0].Metadata.MaskedColumns, []int{0}) || got[0].HasPaths() || len(got[0].Files) != 3 {
		t.Fatal(got)
	}
	for _, arg := range []string{"--source=tui", "--verification=unchecked", "--output-format=json"} {
		if len(deliveryList(t, arg)) != 0 {
			t.Fatal(arg)
		}
	}
	_, msg := run(t, "", 1, "receipts", "paths", "1", "--json")
	if !strings.Contains(msg, "no retained paths") {
		t.Fatal(msg)
	}
	raw, err := os.ReadFile(filepath.Join(receiptDir(t), "receipts.db"))
	for _, bad := range []string{"private_", digest, "MASK_TEST_URL", "SELECT", `"path"`} {
		if err != nil || bytes.Contains(raw, []byte(bad)) {
			t.Fatal("private data in ZIP history", err)
		}
	}
}

func TestDeliveryHistoryMCP(t *testing.T) {
	isolatedCLI(t)
	t.Setenv("PRIVATE_TEST_URL", "demo:")
	run(t, "", 0, "connections", "add", "reader", "--env", "PRIVATE_TEST_URL")
	saveReportSQL(t, "orders", "SELECT id, 'private_cell' AS private_label FROM orders ORDER BY id")
	dir := grantOutputDir(t)
	out, _ := run(t, "", 0, append(reportGrantArgs(dir), "--limit=2", "--json")...)
	var g struct{ Grant mcpserver.Grant }
	if err := json.Unmarshal([]byte(out), &g); err != nil {
		t.Fatal(err)
	}
	params := &mcp.CallToolParams{Name: "run_report", Arguments: map[string]any{"name": "orders"}}
	if r, err := liveGrantCLI(t, g.Grant.ID).CallTool(t.Context(), params); err != nil || r.IsError {
		t.Fatal(err, r)
	}
	if len(deliveryList(t)) != 0 {
		t.Fatal("MCP opted in by default")
	}
	s := liveGrantCLI(t, g.Grant.ID, "--keep-receipts", "3")
	list, err := s.ListTools(t.Context(), nil)
	if err != nil || len(list.Tools) != 1 || list.Tools[0].Name != "run_report" {
		t.Fatal(err, list)
	}
	id := fmt.Sprintf("%d-%032x", time.Now().Unix(), 42)
	arg := map[string]any{"name": "orders", "request_id": id}
	params.Arguments = arg
	for _, recoverOnly := range []bool{false, true} {
		if recoverOnly {
			arg["recover_only"] = true
		}
		r, err := s.CallTool(t.Context(), params)
		if err != nil || r.IsError {
			t.Fatal(err, r)
		}
		body, _ := json.Marshal(r.StructuredContent)
		if bytes.Contains(body, []byte("history")) || bytes.Contains(body, []byte("reader")) {
			t.Fatal("changed MCP receipt")
		}
	}
	entries := deliveryList(t, "--source=mcp", "--conn=reader", "--verification=unchecked")
	if len(entries) != 1 || entries[0].RowCount != 2 || !entries[0].Truncated || entries[0].Report != "orders" || entries[0].HasPaths() || !slices.Equal(entries[0].Metadata.MaskedColumns, []int{1}) {
		t.Fatal(entries)
	}
	raw, err := os.ReadFile(filepath.Join(receiptDir(t), "receipts.db"))
	for _, bad := range []string{id, g.Grant.ID, "private_", "SELECT", dir, "PRIVATE_TEST_URL"} {
		if err != nil || bytes.Contains(raw, []byte(bad)) {
			t.Fatal("private MCP fields", err)
		}
	}
	run(t, "", 0, "receipts", "clear", "--yes")
	if r, err := s.CallTool(t.Context(), params); err != nil || r.IsError || len(deliveryList(t)) != 0 {
		t.Fatal("recovery recreated history", err)
	}
	run(t, "", 0, "grants", "revoke", g.Grant.ID)
	if r, err := s.CallTool(t.Context(), params); err == nil && !r.IsError {
		t.Fatal("revoked call succeeded")
	}
	if len(deliveryList(t)) != 0 {
		t.Fatal("revoked export recorded")
	}
	state, err := mcpserver.LookupExport(t.Context(), id)
	if err != nil || state.Status != "completed" {
		t.Fatal("clear affected recovery", err)
	}
}
