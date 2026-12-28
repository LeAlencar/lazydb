package cli

import (
	"bytes"
	"context"
	"database/sql/driver"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/lealencar/lazydb/internal/activity"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/mcpserver"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"modernc.org/sqlite"
)

// Run two independent stdio servers against synthetic in-memory databases.
// Sleep one SQLite step at a time so cancellation has to reach a real driver
// and the two queries can overlap without busy looping.
func TestActivityProcesses(t *testing.T) {
	if mode := os.Getenv("LAZYDB_TEST_ACTIVITY_SERVER"); mode != "" {
		sqlite.MustRegisterScalarFunction("lazydb_activity_step", 1, func(*sqlite.FunctionContext, []driver.Value) (driver.Value, error) {
			time.Sleep(5 * time.Millisecond)
			return int64(1), nil
		})
		args := []string{"mcp", "--demo"}
		if mode != "demo" {
			args = []string{"mcp", "--grant", mode}
		}
		os.Exit(Run(t.Context(), "test", args, os.Stdin, os.Stdout, os.Stderr))
	}
	isolatedCLI(t)
	run(t, "", 0, "connections", "add", "reader", "--env", "DEMO_FIXTURE")
	g, err := mcpserver.CreateGrant(mcpserver.GrantScope{
		Profile: "reader", Task: "ticket-77", Tools: []string{"query"}, TimeoutMS: 15000, MaxRows: 2, MaxBytes: 512,
	}, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	start := func(mode string) (*mcp.ClientSession, <-chan string) {
		t.Helper()
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestActivityProcesses$")
		home := os.Getenv("XDG_CONFIG_HOME")
		cmd.Env = []string{"XDG_CONFIG_HOME=" + home, "HOME=" + home, "APPDATA=" + home, "USERPROFILE=" + home,
			"LAZYDB_TEST_ACTIVITY_SERVER=" + mode, "LAZYDB_ACTIVITY=1", "DEMO_FIXTURE=demo:", "GORACE=atexit_sleep_ms=0"}
		client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
		s, err := client.Connect(ctx, &mcp.CommandTransport{Command: cmd}, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Close() })
		list, err := s.ListTools(ctx, nil)
		if err != nil || mode != "demo" && (len(list.Tools) != 1 || list.Tools[0].Name != "query") {
			t.Fatal("unexpected tools", err)
		}
		for _, tool := range list.Tools {
			if strings.Contains(tool.Name, "activity") || strings.Contains(tool.Name, "cancel") || strings.Contains(tool.Name, "revoke") {
				t.Fatal("operator action exposed over MCP")
			}
		}
		done := make(chan string, 1)
		go func() {
			const query = "SELECT sum(lazydb_activity_step('private_value')) FROM orders a, orders b, orders c, orders d"
			result, err := s.CallTool(ctx, &mcp.CallToolParams{Name: "query", Arguments: map[string]string{"sql": query}})
			if err != nil || !result.IsError || result.StructuredContent != nil {
				done <- "unexpected query result"
				return
			}
			meta, _ := result.Meta["error"].(map[string]any)
			code, _ := meta["code"].(string)
			done <- code
		}()
		return s, done
	}
	demo, one := start("demo")
	granted, two := start(g.ID)
	m := newActivityView(false)
	m.Update(tea.WindowSizeMsg{Width: 110, Height: 14})
	refresh := func(n int) {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(25 * time.Millisecond) {
			m.Update(readActivity())
			if !m.disconnected && len(m.rows[runningTab]) == n {
				return
			}
		}
		t.Fatalf("expected %d live requests, got %s", n, m.View().Content)
	}
	refresh(2)
	if m.sessions != 2 || len(m.rows[reviewTab]) != 0 || !strings.Contains(m.View().Content, "ticket-77") || !strings.Contains(m.View().Content, "reader") {
		t.Fatal(m.View().Content)
	}
	if m.selected().Target != "demo" {
		m.key("j")
	}
	if m.selected().Target != "demo" {
		t.Fatal("missing direct request")
	}
	confirm := func(key string) {
		t.Helper()
		if m.key(key) != nil || m.confirm == nil {
			t.Fatal("ran without confirmation")
		}
		m.key("esc")
		if m.key("y") != nil {
			t.Fatal("accepted dismissed confirmation")
		}
		m.key(key)
		cmd := m.key("y")
		if cmd == nil {
			t.Fatal("missing confirmed action")
		}
		m.Update(cmd())
	}
	confirm("c")
	if !strings.Contains(m.notice, "Cancel requested") {
		t.Fatal(m.notice)
	}
	if code := <-one; code != "cancelled" {
		t.Fatal(code)
	}
	refresh(1)
	live := m.selected()
	if live.GrantID != g.ID || live.Status != activity.Running || !live.Expires.Equal(g.ExpiresAt.Truncate(time.Millisecond)) {
		t.Fatal("request cancellation crossed sessions")
	}
	if res, err := demo.CallTool(ctx, &mcp.CallToolParams{Name: "query", Arguments: map[string]string{"sql": "SELECT 'private_result' AS private_column"}}); err != nil || res.IsError {
		t.Fatal("request cancellation ended the whole session")
	}
	m.key("tab")
	confirm("r")
	if m.notice != "Grant revoked" {
		t.Fatal(m.notice)
	}
	if code := <-two; code != "permission_denied" {
		t.Fatal(code)
	}
	list, err := granted.ListTools(ctx, nil)
	if err != nil || len(list.Tools) != 0 {
		t.Fatal("revoked session retained tools")
	}
	if err := granted.Close(); err != nil {
		t.Fatal(err)
	}
	if err := demo.Close(); err != nil {
		t.Fatal(err)
	}
	refresh(0)
	if m.sessions != 0 || m.selected().Status != "revoked" || len(m.rows[recentTab]) != 3 {
		t.Fatal("session or outcome cleanup failed", m.View().Content)
	}
	outcomes := map[string]int{}
	for _, r := range m.rows[recentTab] {
		outcomes[r.Status]++
	}
	if outcomes["ok"] != 1 || outcomes["cancelled"] != 1 || outcomes["denied"] != 1 {
		t.Fatal(outcomes)
	}
	cfg, _ := config.Path()
	raw, err := os.ReadFile(filepath.Join(filepath.Dir(cfg), "activity", "requests.db"))
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"SELECT", "private_", "orders", "reader", "DEMO_FIXTURE", "lazydb_activity_step"} {
		if bytes.Contains(raw, []byte(value)) {
			t.Fatalf("unexpected %q in activity store", value)
		}
	}
}
