package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lealencar/lazydb/internal/audit"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestMCPAudit(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "audit")
	t.Setenv(audit.Environment, dir)
	session := audit.StartCLI(io.Discard, "mcp")
	session.Target("private_profile", false)
	s, _ := connectContext(t, session.Context(t.Context()), demo(t), 5*time.Second, nil)
	call(t, s, "query", args{"sql": "SELECT 'private_row' AS private_column FROM orders", "limit": 1}, false)
	call(t, s, "tables", args{"limit": 2}, false)
	call(t, s, "describe", args{"table": "orders"}, false)
	call(t, s, "context", args{"limit": 1}, false)
	call(t, s, "join", args{"from": "orders", "to": "customers"}, false)
	call(t, s, "query", args{"sql": "SELECT * FROM private_table"}, true)
	call(t, s, "query", args{"sql": "SELECT 1", "limit": "private_argument"}, true)
	call(t, s, "query", args{"sql": "SELECT hex(zeroblob(524288))"}, true)
	if _, err := s.CallTool(t.Context(), &mcp.CallToolParams{Name: "private_tool"}); err == nil {
		t.Fatal("unknown tool accepted")
	}
	raw, err := os.ReadFile(filepath.Join(dir, "audit.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"private", "SELECT", "orders", "customers", "zeroblob", "sql"} {
		if bytes.Contains(raw, []byte(forbidden)) {
			t.Fatalf("audit log contains %q", forbidden)
		}
	}
	type result struct {
		Action, Status string
		Count          int
		Truncated      bool
	}
	want := []result{
		{"query", "ok", 1, true}, {"tables", "ok", 2, true}, {"describe", "ok", 4, false},
		{"context", "ok", 1, true}, {"join", "ok", 1, false},
		{"query", "error", 0, false}, {"query", "error", 0, false}, {"query", "error", 0, false},
		{"unknown", "error", 0, false},
	}
	lines := bytes.Split(bytes.TrimSpace(raw), []byte("\n"))
	if len(lines) != len(want) {
		t.Fatalf("got %d calls, want %d", len(lines), len(want))
	}
	for i, line := range lines {
		var got struct {
			Source, Profile string
			result
		}
		if json.Unmarshal(line, &got) != nil || got.Source != "mcp" ||
			!strings.HasPrefix(got.Profile, "profile:") || got.result != want[i] {
			t.Errorf("got %s, want %+v", line, want[i])
		}
	}
}

func TestMCPAuditCancellation(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "audit")
	t.Setenv(audit.Environment, dir)
	session := audit.StartCLI(io.Discard, "mcp")
	session.Target("", true)
	// Exercise the same middleware as stdio. Wait for completion before
	// inspecting the record, even when a client has stopped listening.
	for _, status := range []string{"cancelled", "timeout"} {
		ctx, cancel := context.WithCancel(t.Context())
		timeout := time.Minute
		if status == "timeout" {
			timeout = time.Nanosecond
		}
		handler := (*Policy)(nil).toolCalls(session.Context(t.Context()), timeout)(func(ctx context.Context, _ string, _ mcp.Request) (mcp.Result, error) {
			if status == "cancelled" {
				cancel()
			}
			<-ctx.Done()
			return nil, ctx.Err()
		})
		_, err := handler(ctx, "tools/call", &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Name: "query"}})
		cancel()
		raw, readErr := os.ReadFile(filepath.Join(dir, "audit.jsonl"))
		if err != nil || readErr != nil || !bytes.Contains(raw, []byte(`"status":"`+status+`"`)) {
			t.Fatalf("missing %s: %v %v %s", status, err, readErr, raw)
		}
	}
}
