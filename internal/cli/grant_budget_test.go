package cli

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lealencar/lazydb/internal/mcpserver"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestGrantBudgetCLI(t *testing.T) {
	isolatedCLI(t)
	run(t, "", 0, "connections", "add", "reader", "--env", "GRANT_DEMO")
	base := []string{"grants", "create", "--conn", "reader", "--task", "review", "--ttl", "1m", "--tool", "query"}
	create := readCommandHelp(t, "grants create").Forms[0]
	help, _ := run(t, "", 0, "--help", "--json")
	for _, name := range []string{"total-calls", "total-rows", "total-bytes", "total-exports"} {
		flag := create.Flags[name]
		if flag == nil || flag.Required || flag.Repeatable || flag.Minimum == nil || *flag.Minimum != 1 || flag.Default != "" || !strings.Contains(help, name) {
			t.Fatal("missing task budget discovery", name)
		}
		for _, shell := range []string{"bash", "zsh", "fish"} {
			script, err := completion(shell)
			if err != nil || !strings.Contains(script, name) {
				t.Fatal("missing completion", name)
			}
		}
		for _, value := range []string{"0", "-1", "9223372036854775808", "private_value"} {
			_, msg := run(t, "", 2, slices.Concat(base, []string{"--" + name, value})...)
			if !json.Valid([]byte(msg)) || strings.Contains(msg, "private_value") {
				t.Fatal("unsafe budget error")
			}
		}
		run(t, "", 2, "grants", "list", "--"+name, "1")
		run(t, "", 2, "mcp", "--grant", "private_value", "--"+name, "1")
		run(t, "", 2, slices.Concat(base, []string{"--" + name, "2", "--" + name, "3"})...)
	}
	run(t, "", 2, append(base, "--total-exports", "1")...)
	out, _ := run(t, "", 0, append(base, "--total-calls", "2", "--total-rows", "3", "--total-bytes", "500", "--json")...)
	checkHelpSchema(t, create.Result, out, true)
	var receipt struct{ Grant mcpserver.Grant }
	if err := json.Unmarshal([]byte(out), &receipt); err != nil {
		t.Fatal(err)
	}
	g := receipt.Grant
	if g.Budget == nil || *g.Budget != (mcpserver.GrantBudget{Calls: 2, Rows: 3, Bytes: 500}) ||
		g.Remaining == nil || g.Remaining.TimeMS <= 0 || g.Remaining.TimeMS > 60000 || *g.Remaining.Rows != 3 || g.Remaining.Exports != nil {
		t.Fatal("invalid budget receipt")
	}
	saveReportSQL(t, "orders", "SELECT 1 AS private_label")
	out, _ = run(t, "", 0, append(reportGrantArgs(grantOutputDir(t)), "--total-exports", "1", "--json")...)
	checkHelpSchema(t, create.Result, out, true)
	if !strings.Contains(out, `"budget":{"exports":1}`) {
		t.Fatal("missing export allowance")
	}
	out, _ = run(t, "", 0, "grants", "list", "--format", "table")
	for _, value := range []string{"calls 2/2", "rows 3/3", "bytes 500/500", "exports 1/1"} {
		if !strings.Contains(out, value) {
			t.Fatal("missing human-readable allowance", value)
		}
	}
	out, _ = run(t, "", 0, "grants", "revoke", g.ID, "--json")
	checkHelpSchema(t, readCommandHelp(t, "grants revoke").Forms[0].Result, out, true)
	if !strings.Contains(out, `"remaining"`) || !strings.Contains(out, `"status":"revoked"`) {
		t.Fatal("lost balance on revocation")
	}
}

func TestGrantBudgetProcesses(t *testing.T) {
	const server = "LAZYDB_TEST_GRANT_BUDGET_SERVER"
	if id := os.Getenv(server); id != "" {
		os.Exit(Run(t.Context(), "test", []string{"mcp", "--grant", id}, os.Stdin, os.Stdout, os.Stderr))
	}
	isolatedCLI(t)
	run(t, "", 0, "connections", "add", "reader", "--env", "GRANT_DEMO")
	raw, _ := run(t, "", 0, "grants", "create", "--conn", "reader", "--task", "parallel", "--ttl", "1m", "--tool", "query", "--total-calls", "5", "--total-rows", "10", "--total-bytes", "100000", "--max-bytes", "512", "--limit", "2")
	var receipt struct{ Grant mcpserver.Grant }
	if err := json.Unmarshal([]byte(raw), &receipt); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	start := func(dsn string) *mcp.ClientSession {
		t.Helper()
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestGrantBudgetProcesses$")
		home := os.Getenv("XDG_CONFIG_HOME")
		cmd.Env = []string{"XDG_CONFIG_HOME=" + home, "HOME=" + home, "APPDATA=" + home, "USERPROFILE=" + home,
			server + "=" + receipt.Grant.ID, "GRANT_DEMO=" + dsn, "GORACE=atexit_sleep_ms=0"}
		client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
		s, err := client.Connect(ctx, &mcp.CommandTransport{Command: cmd}, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Close() })
		return s
	}
	sessions := []*mcp.ClientSession{start("demo:"), start("demo:")}
	call := func(s *mcp.ClientSession) *mcp.CallToolResult {
		r, _ := s.CallTool(ctx, &mcp.CallToolParams{Name: "query", Arguments: map[string]string{"sql": "SELECT 1 AS x"}})
		return r
	}
	checkDenied := func(r *mcp.CallToolResult) {
		t.Helper()
		if r == nil || !r.IsError || r.StructuredContent != nil || r.Meta["error"].(map[string]any)["reason"] != "calls_exhausted" {
			t.Fatal("expected call exhaustion")
		}
	}
	results := make(chan *mcp.CallToolResult, 12)
	for i := range cap(results) {
		go func() { results <- call(sessions[i%2]) }()
	}
	success, cost := 0, 0
	for range cap(results) {
		r := <-results
		if r == nil || r.IsError {
			checkDenied(r)
			continue
		}
		if r.Meta["remaining"] == nil {
			t.Fatal("no remaining allowance in response")
		}
		success++
		cost += len(r.Content[0].(*mcp.TextContent).Text)
	}
	if success != 5 {
		t.Fatal("wrong number of admitted calls", success)
	}
	for _, s := range sessions {
		s.Close()
	}
	// No provider is available on restart. Depletion must take precedence.
	checkDenied(call(start("")))
	out, _ := run(t, "", 0, "grants", "list", "--json")
	checkHelpSchema(t, readCommandHelp(t, "grants list").Forms[0].Result, out, true)
	var list struct{ Grants []mcpserver.Grant }
	if json.Unmarshal([]byte(out), &list) != nil || len(list.Grants) != 1 {
		t.Fatal("invalid grant list")
	}
	r := list.Grants[0].Remaining
	if *r.Calls != 0 || *r.Rows != 5 || *r.Bytes != int64(100000-cost) {
		t.Fatal("lost or double-counted cross-process charges")
	}
}
