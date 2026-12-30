package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/mcpserver"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func createTestGrant(t *testing.T) mcpserver.Grant {
	t.Helper()
	out, _ := run(t, "", 0, "grants", "create", "--conn", "reader", "--task", "ticket-42", "--ttl", "10m",
		"--tool", "ping", "--tool", "query", "--timeout", "2s", "--limit", "2", "--max-bytes", "512", "--json")
	checkHelpSchema(t, readCommandHelp(t, "grants create").Forms[0].Result, out, true)
	var receipt struct {
		Action string
		Grant  mcpserver.Grant
	}
	if json.Unmarshal([]byte(out), &receipt) != nil || receipt.Action != "create" {
		t.Fatal("invalid task grant receipt")
	}
	g := receipt.Grant
	if g.ID == "" || g.Status != "active" || g.Profile != "reader" || g.Task != "ticket-42" ||
		!slices.Equal(g.Tools, []string{"ping", "query"}) || g.MaxRows != 2 || g.MaxBytes != 512 ||
		g.TimeoutMS != 2000 || g.ExpiresAt.Sub(g.CreatedAt) != 10*time.Minute {
		t.Fatal("grant scope did not match request")
	}
	return g
}

func TestTaskGrantCLI(t *testing.T) {
	log := fakeOP(t)
	run(t, "", 0, "connections", "add", "reader", "--secret-ref", testSecretRef)
	before := readProfileConfig(t)
	out, _ := run(t, "", 0, "grants", "list", "--json")
	if out != "{\"grants\":[]}\n" {
		t.Fatal(out)
	}
	g := createTestGrant(t)
	path, _ := config.Path()
	data, err := os.ReadFile(filepath.Join(filepath.Dir(path), "grants", g.ID+".json"))
	encoded, _ := json.Marshal(g)
	if err != nil || !bytes.Equal(data, encoded) || bytes.Contains(data, []byte(testSecretRef)) {
		t.Fatal("unexpected grant storage")
	}
	for _, status := range []string{"active", "revoked"} {
		if status == "revoked" {
			out, _ = run(t, "", 0, "grants", "revoke", g.ID, "--json")
			checkHelpSchema(t, readCommandHelp(t, "grants revoke").Forms[0].Result, out, true)
			if !strings.Contains(out, `"status":"revoked"`) {
				t.Fatal(out)
			}
		}
		out, _ = run(t, "", 0, "grants", "list", "--json")
		checkHelpSchema(t, readCommandHelp(t, "grants list").Forms[0].Result, out, true)
		g.Status = status
		want, _ := json.Marshal(map[string][]mcpserver.Grant{"grants": {g}})
		if strings.TrimSpace(out) != string(want) {
			t.Fatal("unexpected list receipt")
		}
		out, _ = run(t, "", 0, "grants", "list", "--format", "table")
		if !strings.Contains(out, g.ID) || !strings.Contains(out, status) || strings.Contains(out, testSecretRef) {
			t.Fatal("missing or unsafe grant summary")
		}
	}
	_, msg := run(t, "", 2, "mcp", "--grant", g.ID)
	if !strings.Contains(msg, "permission_denied") || strings.Contains(msg, g.ID) || before != readProfileConfig(t) {
		t.Fatal("revoked session or modified config")
	}
	if _, err := os.Stat(log); !os.IsNotExist(err) {
		t.Fatal("offline grant management or revoked startup contacted a provider")
	}
}

func TestTaskGrantRejectsInvalidScope(t *testing.T) {
	isolatedCLI(t)
	t.Setenv("LAZYDB_DSN", db.DemoDSN)
	run(t, "", 0, "connections", "add", "reader", "--env", "LAZYDB_GRANT_FIXTURE")
	base := []string{"grants", "create", "--conn", "reader", "--task", "ticket", "--ttl", "1m", "--tool", "tables"}
	for _, flags := range [][]string{
		{"--tool", "tables"}, {"--tool", "run_report"}, {"--tool", "list_reports"}, {"--tool", "list_connections"},
		{"--tool", "*"}, {"--tool", ""}, {"--tool", "private_value"}, {"--limit", "201"}, {"--max-bytes", "0"},
		{"--max-bytes", "1048577"}, {"--timeout", "1ns"}, {"--timeout", "0s"}, {"--ttl", "5m"},
		{"--demo=false"}, {"--grant", "private_value"}, {"--policy", "private_value"}, {"--dsn", "private_value"},
		{"--conn", "other"}, {"--json", "--format", "table"}, {"--production"}, {"--format", "csv"},
	} {
		_, msg := run(t, "", 2, slices.Concat(base, flags)...)
		if strings.Contains(msg, "private_value") {
			t.Fatal("unsafe grant error")
		}
	}
	for _, args := range [][]string{
		{"--json", "--grant", "private_value"}, {"--json", "--ttl", "1m"},
		base[:8], {"grants", "create"}, {"grants", "list", "--conn", "reader"}, {"grants", "revoke"},
		{"grants", "revoke", "private_value", "--demo"}, {"grants", "create", "--ttl", "private_value"},
		{"query", "--grant", "private_value"}, {"mcp", "--grant", ""}, {"mcp", "--grant", "../private_value"},
		{"mcp", "--grant", "private_value", "--timeout", "private_value"}, {"ping", "--task", "private_value"},
	} {
		_, msg := run(t, "", 2, args...)
		if strings.Contains(msg, "private_value") || !json.Valid([]byte(msg)) {
			t.Fatal("unsafe task grant error")
		}
	}
	for index, value := range map[int]string{5: "postgres://private_value", 7: "1h1s"} {
		invalid := slices.Clone(base)
		invalid[index] = value
		run(t, "", 2, invalid...)
	}
	out, _ := run(t, "", 0, "grants", "list")
	if out != "{\"grants\":[]}\n" {
		t.Fatal("an invalid scope left a grant behind")
	}
}

func TestTaskGrantExactProfile(t *testing.T) {
	isolatedCLI(t)
	t.Setenv("LAZYDB_DSN", db.DemoDSN)
	t.Setenv("PRIVATE_FIXTURE", db.DemoDSN)
	cfg := config.Config{
		Connections: []config.Connection{{Name: "reader", Env: "PRIVATE_FIXTURE"}, {Name: "prod", Env: "PRIVATE_FIXTURE", Production: true}},
		Clients:     []config.Client{{Name: "shop", Profiles: []string{"reader"}, Aliases: config.ClientAliases{"dev": "reader"}}},
	}
	save := func() {
		if err := config.Save(&cfg); err != nil {
			t.Fatal(err)
		}
	}
	save()
	for _, name := range []string{"prod", "Reader", "missing", "shop/dev"} {
		_, msg := run(t, "", 1, "grants", "create", "--conn", name, "--task", "abc", "--tool", "ping", "--ttl", "1m")
		if !strings.Contains(msg, "permission_denied") {
			t.Fatal(msg)
		}
	}
	g := createTestGrant(t)
	for _, extra := range [][]string{
		{"--grant", g.ID}, {"--conn", "prod"}, {"--dsn", "private_value"}, {"--demo=false"}, {"--sqlite", "private_value"},
		{"--policy", "private_value"}, {"--discovery", "private_value"}, {"--json"}, {"--limit", "200"}, {"--timeout", "0s"},
	} {
		_, msg := run(t, "", 2, append([]string{"mcp", "--grant", g.ID}, extra...)...)
		if !json.Valid([]byte(msg)) || strings.Contains(msg, "private_value") {
			t.Fatal(msg)
		}
	}
	if out, _ := run(t, "", 0, "mcp", "--grant", g.ID); out != "" {
		t.Fatal("unexpected stdio output")
	}
	cfg.Connections[0].Production = true
	save()
	run(t, "", 2, "mcp", "--grant", g.ID)
	cfg.Connections[0].Production = false
	cfg.Connections = append(cfg.Connections, cfg.Connections[0])
	save()
	run(t, "", 2, "mcp", "--grant", g.ID)
	cfg.Connections = nil
	save()
	run(t, "", 2, "mcp", "--grant", g.ID)
	run(t, "", 0, "grants", "revoke", g.ID)
}

func TestTaskGrantAudit(t *testing.T) {
	isolatedCLI(t)
	run(t, "", 0, "connections", "add", "reader", "--env", "LAZYDB_GRANT_FIXTURE")
	dir := filepath.Join(t.TempDir(), "audit")
	t.Setenv("LAZYDB_AUDIT_DIR", dir)
	g := createTestGrant(t)
	run(t, "", 0, "grants", "list")
	run(t, "", 0, "grants", "revoke", g.ID)
	log, err := os.ReadFile(filepath.Join(dir, "audit.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{g.Task, g.Profile, g.ID, "LAZYDB_GRANT_FIXTURE"} {
		if bytes.Contains(log, []byte(value)) {
			t.Fatal("grant metadata exposed by audit")
		}
	}
	for _, action := range []string{"grants create", "grants list", "grants revoke"} {
		if !bytes.Contains(log, []byte(action)) {
			t.Fatal("missing grant audit event", action)
		}
	}
}

func TestTaskGrantLiveCLI(t *testing.T) {
	isolatedCLI(t)
	t.Setenv("LAZYDB_GRANT_FIXTURE", db.DemoDSN)
	run(t, "", 0, "connections", "add", "reader", "--env", "LAZYDB_GRANT_FIXTURE")
	g := createTestGrant(t)
	session := liveGrantCLI(t, g.ID)
	ctx := t.Context()
	list, err := session.ListTools(ctx, nil)
	if err != nil || len(list.Tools) != 2 || list.Tools[0].Name != "ping" || list.Tools[1].Name != "query" {
		t.Fatal("unexpected granted tools")
	}
	run(t, "", 0, "grants", "revoke", g.ID)
	list, err = session.ListTools(ctx, nil)
	if err != nil || len(list.Tools) != 0 {
		t.Fatal("live CLI session still advertises revoked tools")
	}
	res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "ping", Arguments: map[string]any{}})
	if err != nil || !res.IsError || res.StructuredContent != nil {
		t.Fatal("cached call succeeded after revocation")
	}
}

func liveGrantCLI(t *testing.T, id string, extra ...string) *mcp.ClientSession {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	stdin, send := io.Pipe()
	recv, stdout := io.Pipe()
	var stderr bytes.Buffer
	done := make(chan int, 1)
	go func() {
		code := Run(ctx, "test", append([]string{"mcp", "--grant", id}, extra...), stdin, stdout, &stderr)
		stdout.Close()
		done <- code
	}()
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	session, err := client.Connect(ctx, &mcp.IOTransport{Reader: recv, Writer: send}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { session.Close() })
	t.Cleanup(func() {
		send.Close()
		select {
		case code := <-done:
			if code != 0 || stderr.Len() != 0 {
				t.Fatal("unexpected MCP stderr or exit")
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	})
	return session
}
