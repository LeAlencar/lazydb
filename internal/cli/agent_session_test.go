package cli

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/mcpserver"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestAgentSessionOffline(t *testing.T) {
	log := fakeOP(t)
	run(t, "", 0, "connections", "add", "reader", "--secret-ref", testSecretRef)
	before := readProfileConfig(t)
	path, _ := config.Path()
	audit := filepath.Join(t.TempDir(), "audit")
	t.Setenv("LAZYDB_AUDIT_DIR", audit)
	t.Setenv("LAZYDB_ACTIVITY", "1")
	doc := readCommandHelp(t, "agent session")
	base := []string{"agent", "session", "--conn", "reader", "--task", "case_7", "--ttl", "3m", "--json"}
	out, _ := run(t, "", 0, base...)
	checkHelpSchema(t, doc.Forms[0].Result, out, true)
	checkHelpSchema(t, doc.Forms[0].Result, strings.Replace(out, `"ping"`, `"propose_export"`, 1), false)
	checkHelpSchema(t, doc.Forms[0].Result, strings.Replace(out, `"calls":10,`, "", 1), false)
	var plan agentSessionPreview
	if err := json.Unmarshal([]byte(out), &plan); err != nil || plan.Applied || plan.TTL != "3m0s" ||
		!slices.Equal(plan.Grant.Tools, []string{"ping"}) || plan.Grant.TimeoutMS != 5000 || plan.Grant.MaxRows != 20 ||
		plan.Grant.MaxBytes != 65536 || plan.Grant.Budget == nil || *plan.Grant.Budget != (mcpserver.GrantBudget{Calls: 10, Rows: 100, Bytes: 262144}) ||
		!strings.Contains(plan.Next, "--apply") || strings.Contains(out, testSecretRef) {
		t.Fatal("unexpected default plan")
	}
	for _, key := range []string{"id", "status", "expires_at", "launch", "revoke"} {
		if strings.Contains(out, `"`+key+`":`) {
			t.Fatal("preview returned issued grant data", key)
		}
	}
	args := slices.Concat(base, []string{"--tool", "tables", "--tool", "describe", "--timeout", "1500ms", "--limit", "2", "--max-bytes", "2048",
		"--total-calls", "3", "--total-rows", "4", "--total-bytes", "4096"})
	out, _ = run(t, "", 0, args...)
	want := mcpserver.GrantScope{Profile: "reader", Task: "case_7", Tools: []string{"tables", "describe"},
		TimeoutMS: 1500, MaxRows: 2, MaxBytes: 2048, Budget: &mcpserver.GrantBudget{Calls: 3, Rows: 4, Bytes: 4096}}
	if json.Unmarshal([]byte(out), &plan) != nil || !reflect.DeepEqual(plan.Grant, want) || strings.Contains(out, testSecretRef) {
		t.Fatal("preview did not reflect explicit limits")
	}
	run(t, "", 2, append(base, "--tool", "run_report")...)
	run(t, "", 2, append(base, "--limit", "do_not_emit")...)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if status := Run(ctx, "test", append(args, "--apply"), nil, io.Discard, io.Discard); status != 1 {
		t.Fatal("cancelled session accepted")
	}
	for _, p := range []string{log, audit, filepath.Join(filepath.Dir(path), "grants")} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatal("preview or cancellation contacted provider or wrote state")
		}
	}

	out, _ = run(t, "", 0, append(args, "--apply")...)
	checkHelpSchema(t, doc.Forms[0].Result, out, true)
	var result agentSessionReceipt
	if json.Unmarshal([]byte(out), &result) != nil || !result.Applied || result.Grant.ID == "" || result.Grant.Status != "active" ||
		!reflect.DeepEqual(result.Grant.GrantScope, want) || result.Grant.ExpiresAt.Sub(result.Grant.CreatedAt) != 3*time.Minute ||
		result.Grant.Remaining == nil || result.TTL != plan.TTL || !slices.Equal(result.Launch, []string{"lazydb", "mcp", "--grant", result.Grant.ID, "--timeout", "1.5s"}) ||
		strings.Contains(out, testSecretRef) || strings.Contains(out, "do_not_emit") {
		t.Fatal("unexpected session receipt")
	}
	if _, err := os.Stat(log); !os.IsNotExist(err) || readProfileConfig(t) != before {
		t.Fatal("offline operation invoked provider or changed profile settings")
	}
	data, err := os.ReadFile(filepath.Join(audit, "audit.jsonl"))
	if err != nil || !strings.Contains(string(data), "grants create") {
		t.Fatal("missing creation audit")
	}
	for _, value := range []string{testSecretRef, result.Grant.ID, want.Task, want.Profile} {
		if strings.Contains(string(data), value) {
			t.Fatal("private session details in audit")
		}
	}
}

func TestAgentSessionRejectsInvalidScope(t *testing.T) {
	isolatedCLI(t)
	t.Setenv("LAZYDB_DSN", db.DemoDSN)
	audit := filepath.Join(t.TempDir(), "audit")
	t.Setenv("LAZYDB_AUDIT_DIR", audit)
	cfg := &config.Config{Connections: []config.Connection{
		{Name: "reader", Env: "AGENT_DEMO"}, {Name: "prod", Env: "AGENT_DEMO", Production: true},
		{Name: "ambiguous", Env: "AGENT_DEMO"}, {Name: "ambiguous", Env: "AGENT_DEMO"},
	}, Clients: []config.Client{{Name: "shop", Profiles: []string{"reader"}, Aliases: config.ClientAliases{"dev": "reader"}}}}
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	doc := readCommandHelp(t, "agent session")
	base := []string{"agent", "session", "--task", "review", "--ttl", "10m", "--json"}
	reject := func(code int, extra ...string) {
		t.Helper()
		for _, apply := range [][]string{nil, {"--apply"}} {
			_, msg := run(t, "", code, slices.Concat(base, extra, apply)...)
			checkHelpSchema(t, doc.ErrorSchema, msg, true)
			if strings.Contains(msg, "do_not_emit") {
				t.Fatal("unsafe session error")
			}
		}
	}
	reject(2)
	for _, name := range []string{"prod", "missing", "ambiguous", "Reader"} {
		reject(1, "--conn", name)
	}
	for _, name := range []string{"", "shop/dev", "demo:", "postgres://do_not_emit"} {
		reject(2, "--conn", name)
	}
	base = append(base, "--conn", "reader")
	for _, flags := range [][]string{
		{"--demo"}, {"--demo=false"}, {"--dsn=do_not_emit"}, {"--sqlite", "do_not_emit"}, {"--conn", "reader"},
		{"--policy", "do_not_emit"}, {"--discovery", "do_not_emit"}, {"--grant", "do_not_emit"}, {"--client", "codex"},
		{"--tool", "query", "--tool", "query"}, {"--tool", ""}, {"--tool", "do_not_emit"}, {"--tool", "tables", "--tool", "run_report"},
		{"--tool", "propose_export", "--allow-sql"}, {"--tool", "query", "--tool", "propose_export"}, {"--allow-sql=false"},
		{"--report", "orders"}, {"--mask", "do_not_emit"}, {"--output-dir", "do_not_emit"}, {"--total-exports", "1"},
		{"--limit", "0"}, {"--limit", "201"}, {"--max-bytes", "1048577"}, {"--max-bytes", "0"}, {"--timeout", "1.1ms"},
		{"--timeout", "0"}, {"--total-calls", "0"}, {"--total-rows", "-1"}, {"--total-bytes", "0"}, {"--total-calls", "do_not_emit"},
		{"--total-calls", "1", "--total-calls", "2"}, {"--dry-run"}, {"--apply=false"}, {"--format", "table"}, {"extra"},
	} {
		reject(2, flags...)
	}
	for _, ttl := range []string{"999ms", "1h1s", "do_not_emit"} {
		base[5] = ttl
		reject(2)
	}
	base = []string{"agent", "session", "--conn", "reader"}
	reject(2, "--task", "review")
	reject(2, "--ttl", "1m")
	reject(2, "--task", "do_not_emit/secret", "--ttl", "1m")
	path, _ := config.Path()
	for _, p := range []string{audit, filepath.Join(filepath.Dir(path), "grants")} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatal("invalid session created state")
		}
	}
}

func TestAgentSessionLiveIsolation(t *testing.T) {
	isolatedCLI(t)
	t.Setenv("AGENT_DEMO", db.DemoDSN)
	run(t, "", 0, "connections", "add", "reader", "--env", "AGENT_DEMO")
	ctx := t.Context()
	start := func(task, ttl, tool string) (agentSessionReceipt, *mcp.ClientSession) {
		t.Helper()
		out, _ := run(t, "", 0, "agent", "session", "--conn", "reader", "--task", task, "--ttl", ttl, "--tool", tool, "--total-calls", "2", "--apply")
		var r agentSessionReceipt
		if json.Unmarshal([]byte(out), &r) != nil || !slices.Equal(r.Launch, []string{"lazydb", "mcp", "--grant", r.Grant.ID}) ||
			!slices.Equal(r.Revoke, []string{"lazydb", "grants", "revoke", r.Grant.ID, "--json"}) || !slices.Equal(r.Check, []string{"lazydb", "grants", "list", "--json"}) {
			t.Fatal("invalid operator commands")
		}
		s := liveGrantCLI(t, r.Grant.ID)
		list, err := s.ListTools(ctx, nil)
		if err != nil || len(list.Tools) != 1 || list.Tools[0].Name != tool {
			t.Fatal("incorrect session scope")
		}
		return r, s
	}
	call := func(s *mcp.ClientSession, tool string, denied bool) {
		t.Helper()
		r, err := s.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: map[string]any{}})
		if err != nil || r.IsError != denied || (r.StructuredContent == nil) != denied {
			t.Fatalf("unexpected %s call result, denied=%t, err=%v", tool, denied, err)
		}
	}
	first, catalog := start("catalog", "1m", "tables")
	call(catalog, "tables", false)
	second, probe := start("probe", "2s", "ping")
	if first.Grant.ID == second.Grant.ID {
		t.Fatal("reused grant")
	}
	run(t, "", 0, first.Revoke[1:]...)
	call(catalog, "tables", true)
	call(probe, "ping", false)
	time.Sleep(time.Until(second.Grant.ExpiresAt))
	call(probe, "ping", true)
	for _, s := range []*mcp.ClientSession{catalog, probe} {
		if list, err := s.ListTools(ctx, nil); err != nil || len(list.Tools) != 0 {
			t.Fatal("inactive session still advertises tools")
		}
	}
	out, _ := run(t, "", 0, second.Check[1:]...)
	var list struct{ Grants []mcpserver.Grant }
	if json.Unmarshal([]byte(out), &list) != nil || len(list.Grants) != 2 {
		t.Fatal("expected two stored grants")
	}
	status := map[string]string{first.Grant.ID: "revoked", second.Grant.ID: "expired"}
	for _, g := range list.Grants {
		if g.Status != status[g.ID] || g.Remaining == nil || g.Remaining.Calls == nil || *g.Remaining.Calls != 1 {
			t.Fatal("session status or budget crossed grants")
		}
	}
}
