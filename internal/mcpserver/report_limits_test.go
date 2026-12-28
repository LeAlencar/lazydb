package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/export"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestReportExecutionLimits(t *testing.T) {
	_, dir := reportFixtures(t, "SELECT id, 'private_value' AS secret FROM orders ORDER BY id")
	base := strings.Replace(reportsPolicy(dir), `["csv","html","xlsx"]`, `["csv"]`, 1)
	start := func(rows, size, fileLimit int) *mcp.ClientSession {
		t.Helper()
		body := fmt.Sprintf("limits.max_rows=%d\nlimits.max_bytes=%d\n", rows, size) +
			strings.Replace(base, "1048576", fmt.Sprint(fileLimit), 1)
		s, _ := connectPolicy(t, demo(t), time.Second, loadPolicy(t, body))
		return s
	}
	in := args{"name": "orders"}
	run := func(s *mcp.ClientSession, want int) int {
		t.Helper()
		got := call(t, s, "run_report", in, false)
		var receipt export.Summary
		if json.Unmarshal([]byte(got), &receipt) != nil || receipt.RowCount != want || !receipt.Truncated || len(receipt.Files) != 1 {
			t.Fatalf("invalid receipt: %s", got)
		}
		path := filepath.Join(dir, receipt.Files[0])
		data, err := os.ReadFile(path)
		if err != nil || strings.Count(string(data), "[REDACTED]") != want || strings.Contains(string(data), "private_value") {
			t.Fatal("invalid masked report")
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		return len(data) + len(got)
	}

	// max_bytes is itself encoded in the receipt. Measure with the
	// same decimal width as the exact and one-byte-short budgets.
	s := start(1, 999, 4096)
	assertTools(t, s, "describe_report", "list_reports", "run_report")
	deniedTool(t, s, "query")
	checkToolError(t, s, "run_report", args{"name": "orders", "max_rows": 3}, "invalid_input", "correct_input")
	total := run(s, 1)
	if total <= 100 || total > 999 {
		t.Fatalf("expected three-digit boundary budgets, got %d bytes", total)
	}
	run(start(20, 4096, 4096), 2) // the report-specific row limit wins
	run(start(1, total, 4096), 1)
	for _, limits := range [][2]int{{1, 4096}, {4096, 1}, {total - 1, 4096}} {
		// The last limit fits the file and the receipt separately.
		s := start(1, limits[0], limits[1])
		checkToolError(t, s, "run_report", in, "invalid_input", "correct_input")
		assertEmpty(t, dir)
	}
	checkToolError(t, start(1, 1, 4096), "list_reports", args{}, "invalid_input", "correct_input")
}

func TestLateReportDenial(t *testing.T) {
	testLateReportDenial(t, "run_report")
}

func TestLateSQLExportDenial(t *testing.T) {
	testLateReportDenial(t, SQLExportTool)
}

func testLateReportDenial(t *testing.T, tool string) {
	t.Helper()
	for _, mode := range []string{"expiry", "cancellation"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			root, err := os.OpenRoot(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			synctest.Test(t, func(t *testing.T) {
				p := &Policy{tools: map[string]bool{tool: true}, expiresAt: new(time.Now().Add(time.Second))}
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				handler := p.toolCalls(t.Context(), time.Minute)(func(ctx context.Context, _ string, _ mcp.Request) (mcp.Result, error) {
					pending := ctx.Value(reportKey{}).(*export.PendingReport)
					_, err := export.Snapshot(ctx, &db.QueryResult{Columns: []string{"x"}}, export.Options{
						Root: root, CSV: "a.csv", HTML: "b.html", Pending: pending,
					})
					if err != nil || pending.Bytes == 0 {
						t.Fatalf("could not prepare files: %v", err)
					}
					if mode == "expiry" {
						time.Sleep(time.Second)
					} else {
						cancel()
					}
					return &mcp.CallToolResult{StructuredContent: json.RawMessage(`{"files":["a.csv","b.html"]}`)}, nil
				})
				result, err := handler(ctx, "tools/call", &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Name: tool}})
				if err != nil || !result.(*mcp.CallToolResult).IsError || result.(*mcp.CallToolResult).StructuredContent != nil {
					t.Fatal("released late receipt")
				}
				assertEmpty(t, dir)
			})
		})
	}
}
