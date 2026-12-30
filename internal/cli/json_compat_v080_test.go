package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/testutil"
)

func TestAgentJSONV080Compatibility(t *testing.T) {
	dir, err := filepath.Abs("testdata/json-compat")
	if err != nil {
		t.Fatal(err)
	}
	policy, err := filepath.Abs("../../docs/mcp-discovery.example.toml")
	if err != nil {
		t.Fatal(err)
	}
	got := captureAgentV080(t, policy)
	if !reflect.DeepEqual(got, captureAgentV080(t, policy)) {
		t.Fatal("v0.8.0 compatibility capture changed between isolated replays")
	}
	checkAgentJSONBaseline(t, dir, "v0.8.0", got)
}

func captureAgentV080(t *testing.T, policy string) map[string]any {
	t.Helper()
	isolatedCLI(t)
	t.Chdir(testutil.RealTempDir(t))
	t.Setenv("LAZYDB_ACTIVITY", "")
	t.Setenv("LAZYDB_COMPAT_DEMO", db.DemoDSN)
	for _, profile := range []string{"reader", "inventory_reader", "sales_reader"} {
		run(t, "", 0, "connections", "add", profile, "--env", "LAZYDB_COMPAT_DEMO")
	}

	got := map[string]any{}
	capture := agentJSONRecorder(t, got)
	capture("brief", "", "help", "--brief")
	capture("capabilities", "", "capabilities", "--discovery", policy)
	capture("usage", "", "capabilities", "--discovery", policy, "--demo")

	// Verify volatile grant fields against the creation receipt before omission.
	g := createTestGrant(t)
	capture("tasks", "", "grants", "list")
	list, _ := got["tasks"].(map[string]any)["stdout"].(map[string]any)
	grants, _ := list["grants"].([]any)
	if len(grants) != 1 {
		t.Fatal("expected one task grant")
	}
	task, _ := grants[0].(map[string]any)
	if task["id"] != g.ID || task["created_at"] != g.CreatedAt.Format(time.RFC3339Nano) ||
		task["expires_at"] != g.ExpiresAt.Format(time.RFC3339Nano) {
		t.Fatal("task identity or lifetime differs from creation receipt")
	}
	delete(task, "id")
	delete(task, "created_at")
	delete(task, "expires_at")

	saveReportSQL(t, "orders", "SELECT id, status FROM orders WHERE id >= {{first:int}} ORDER BY id")
	capture("preview", "", "--conn", "reader", "report", "preview", "orders", "--param", "first=105",
		"--mask", "status", "--limit", "2")
	args := []string{"--conn", "reader", "report", "deliver", "orders", "--param", "first=105",
		"--output-format", "csv", "--mask", "status", "--zip", "orders.zip"}
	capture("plan", "", append(args, "--require-mask", "1", "--dry-run")...)
	capture("missing_mask", "", append(args, "--require-mask", "0")...)
	if _, err := os.Stat("orders.zip"); !os.IsNotExist(err) {
		t.Fatal("unexpected ZIP before successful delivery")
	}
	receipt := capture("delivery", "", append(args, "--require-mask", "1")...)
	_, files := readDeliveredZIP(t, string(receipt))
	rows, err := csv.NewReader(strings.NewReader(files["report.csv"])).ReadAll()
	want := [][]string{{"id", "status"}, {"105", "[REDACTED]"}, {"106", "[REDACTED]"}, {"107", "[REDACTED]"}}
	if err != nil || !reflect.DeepEqual(rows, want) {
		t.Fatal("expected three masked rows in the verified ZIP")
	}

	got["mcp"] = agentMCPDiscovery(t, policy)
	return got
}

// Drive the real stdio entry point one request at a time. Read wire objects
// before a typed client could drop unknown fields or fill in missing ones.
func agentMCPDiscovery(t *testing.T, policy string) map[string]any {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	stdin, send := io.Pipe()
	recv, stdout := io.Pipe()
	context.AfterFunc(ctx, func() {
		send.Close()
		recv.Close()
	})
	var stderr bytes.Buffer
	done := make(chan struct{})
	defer func() {
		cancel()
		<-done
	}()
	var code int
	go func() {
		defer close(done)
		code = Run(ctx, "test", []string{"mcp", "--discovery", policy}, stdin, stdout, &stderr)
		stdin.Close()
		stdout.Close()
	}()
	writer := json.NewEncoder(send)
	reader := bufio.NewReader(recv)
	results := map[string]any{}
	request := func(id, method string, params any) {
		t.Helper()
		msg := map[string]any{"jsonrpc": "2.0", "method": method, "params": params}
		if id != "" {
			msg["id"] = id
		}
		if err := writer.Encode(msg); err != nil {
			t.Fatal(err)
		}
		if id == "" {
			return
		}
		line, err := reader.ReadBytes('\n')
		var response map[string]any
		if err != nil || json.Unmarshal(line, &response) != nil || response["id"] != id ||
			response["jsonrpc"] != "2.0" || response["error"] != nil {
			t.Fatalf("invalid MCP response to %s", id)
		}
		result, ok := response["result"].(map[string]any)
		if !ok {
			t.Fatalf("missing MCP result for %s", id)
		}
		if method == "tools/call" {
			agentMCPContent(t, result)
		}
		results[id] = result
	}
	request("initialize", "initialize", map[string]any{
		"protocolVersion": "2025-11-25", "capabilities": map[string]any{},
		"clientInfo": map[string]string{"name": "fixture", "version": "1"},
	})
	request("", "notifications/initialized", map[string]any{})
	request("tools", "tools/list", map[string]any{})
	request("connections", "tools/call", map[string]any{"name": "list_connections", "arguments": map[string]any{}})
	for _, c := range []struct{ id, connection string }{{"query", "sales"}, {"denial", "catalog"}} {
		request(c.id, "tools/call", map[string]any{"name": "query", "arguments": map[string]any{
			"connection": c.connection, "sql": "SELECT id, NULL AS value, '' AS value, 'NULL' AS value FROM orders ORDER BY id",
		}})
	}
	send.Close()
	if _, err := reader.ReadByte(); err != io.EOF {
		t.Fatal("unexpected trailing output on MCP stdout")
	}
	<-done
	if stderr.Len() != 0 || code != 0 {
		t.Fatal("unexpected MCP diagnostic or exit")
	}
	return map[string]any{"exit": float64(code), "stderr": nil, "stdout": results}
}

// Success text repeats structuredContent. Compare it as JSON, then keep
// only the block type and the structured copy so new fields stay compatible.
func agentMCPContent(t *testing.T, result map[string]any) {
	t.Helper()
	content, _ := result["content"].([]any)
	if len(content) != 1 {
		t.Fatal("expected a single MCP content block")
	}
	block, _ := content[0].(map[string]any)
	text, _ := block["text"].(string)
	if block["type"] != "text" || text == "" {
		t.Fatal("expected nonempty MCP text")
	}
	if result["isError"] == true {
		if _, ok := result["structuredContent"]; ok {
			t.Fatal("unexpected data in MCP error")
		}
		return
	}
	if _, ok := result["isError"]; !ok {
		result["isError"] = false
	}
	doc, err := agentJSONStream([]byte(text))
	if err != nil || !reflect.DeepEqual(doc, result["structuredContent"]) {
		t.Fatal("MCP text and structured result disagree")
	}
	delete(block, "text")
}
