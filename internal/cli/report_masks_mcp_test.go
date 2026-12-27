package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lealencar/lazydb/internal/export"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Exercise the CLI's actual policy-to-profile binding and both MCP response
// representations, including a missing profile label on an empty result.
func TestRequiredReportMasksMCP(t *testing.T) {
	reportMaskProfiles(t)
	saveReportSQL(t, "orders", `SELECT 'private-profile' AS email, 'private-policy' AS tag, 7 AS id`)
	saveReportSQL(t, "count", `SELECT 'private-policy' AS tag WHERE 0`)
	dir := filepath.Join(t.TempDir(), "output")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	policy := fmt.Sprintf(`profile="reader"
mode="reports-only"
tools=["run_report"]
reports=["orders","count"]
[output]
directory=%q
formats=["csv","html"]
max_rows=2
max_bytes=1048576
[[output.masks]]
report="orders"
columns=["tag"]
[[output.masks]]
report="count"
columns=["tag"]
`, dir)
	path := filepath.Join(t.TempDir(), "policy.toml")
	if err := os.WriteFile(path, []byte(policy), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	stdin, send := io.Pipe()
	recv, stdout := io.Pipe()
	var stderr bytes.Buffer
	done := make(chan int, 1)
	go func() {
		code := Run(ctx, "test", []string{"mcp", "--policy", path}, stdin, stdout, &stderr)
		stdout.Close()
		done <- code
	}()
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	session, err := client.Connect(ctx, &mcp.IOTransport{Reader: recv, Writer: send}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	call := func(name string, wantError bool) string {
		t.Helper()
		result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "run_report", Arguments: map[string]string{"name": name}})
		if err != nil || result.IsError != wantError || len(result.Content) != 1 {
			t.Fatal("unexpected run_report outcome", name, err)
		}
		text := result.Content[0].(*mcp.TextContent).Text
		raw, err := json.Marshal(result.StructuredContent)
		if err != nil || strings.Contains(text, "private-") || bytes.Contains(raw, []byte("private-")) ||
			wantError && result.StructuredContent != nil || !wantError && string(raw) != text {
			t.Fatal("unsafe MCP result", err)
		}
		return text
	}
	call("count", true)
	if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
		t.Fatal("left partial MCP files", err)
	}
	var receipt export.Summary
	if err := json.Unmarshal([]byte(call("orders", false)), &receipt); err != nil || len(receipt.Files) != 2 || receipt.RowCount != 1 {
		t.Fatal("invalid MCP receipt", err)
	}
	for _, file := range receipt.Files {
		data, err := os.ReadFile(filepath.Join(dir, file))
		if err != nil || bytes.Contains(data, []byte("private-")) || bytes.Count(data, []byte("[REDACTED]")) != 2 {
			t.Fatal("MCP failed to enforce both rules", file, err)
		}
	}
	send.Close()
	select {
	case code := <-done:
		if code != 0 || stderr.Len() != 0 {
			t.Fatal("unexpected MCP stderr or exit code", code)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}
