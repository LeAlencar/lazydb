package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/BurntSushi/toml"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/skills"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func agentFixture(t *testing.T, dir, path, content string) {
	t.Helper()
	file := filepath.Join(dir, path)
	if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}

func readAgentFixture(t *testing.T, dir, path string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, path))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func runAgentPlan(t *testing.T, client, dir string, flags ...string) agentPlan {
	t.Helper()
	args := []string{"agent", "init", "--client", client, "--output-dir", dir, "--json"}
	out, _ := run(t, "", 0, append(args, flags...)...)
	checkHelpSchema(t, readCommandHelp(t, "agent init").Forms[0].Result, out, true)
	var p agentPlan
	if err := json.Unmarshal([]byte(out), &p); err != nil || strings.Contains(out, "do_not_emit") || p.Client != client || p.Next == "" || p.Remove == "" {
		t.Fatal("invalid or unsafe agent plan", err)
	}
	return p
}

// Parse the two client formats independently of the conflict detector.
func agentDemoArgs(t *testing.T, client, raw string) []string {
	t.Helper()
	var doc struct {
		Servers map[string]struct {
			Command string   `json:"command" toml:"command"`
			Args    []string `json:"args" toml:"args"`
			Type    string   `json:"type" toml:"type"`
		} `json:"mcpServers" toml:"mcp_servers"`
	}
	if client == "codex" {
		meta, err := toml.Decode(raw, &doc)
		if err != nil || len(meta.Undecoded()) != 0 || doc.Servers["lazydb"].Type != "" {
			t.Fatal("invalid Codex server", err)
		}
	} else {
		d := json.NewDecoder(strings.NewReader(raw))
		d.DisallowUnknownFields()
		if err := d.Decode(&doc); err != nil || doc.Servers["lazydb"].Type != "stdio" {
			t.Fatal("invalid Claude Code server", err)
		}
	}
	if len(doc.Servers) != 1 || doc.Servers["lazydb"].Command != "lazydb" {
		t.Fatal("expected one lazydb entry")
	}
	return doc.Servers["lazydb"].Args
}

func TestAgentInitDemo(t *testing.T) {
	isolatedCLI(t)
	t.Setenv("LAZYDB_DSN", "do_not_emit")
	for _, tc := range []struct{ client, skill, config string }{
		{"codex", ".agents/skills/lazydb/SKILL.md", ".codex/config.toml"},
		{"claude", ".claude/skills/lazydb/SKILL.md", ".mcp.json"},
	} {
		t.Run(tc.client, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("LAZYDB_AUDIT_DIR", dir)
			p := runAgentPlan(t, tc.client, dir, "--demo")
			want := []agentFile{{tc.skill, "create"}, {tc.config, "create"}}
			if p.Applied || p.Directory != dir || !slices.Equal(p.Files, want) || p.Import != "" || !strings.Contains(p.Next, "7") {
				t.Fatal("wrong demo preview")
			}
			if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
				t.Fatal("preview wrote files")
			}
			t.Setenv("LAZYDB_AUDIT_DIR", "")
			applied := runAgentPlan(t, tc.client, dir, "--demo", "--apply")
			raw := readAgentFixture(t, dir, tc.config)
			if !applied.Applied || !slices.Equal(applied.Files, want) || raw != p.MCPConfig || readAgentFixture(t, dir, tc.skill) != skills.LazyDB {
				t.Fatal("project files differ from preview or embedded skill")
			}
			args := agentDemoArgs(t, tc.client, raw)
			if !slices.Equal(args, []string{"mcp", "--demo"}) {
				t.Fatal("wrong demo arguments")
			}
			info, err := os.Stat(filepath.Join(dir, tc.config))
			if err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
				t.Fatal("expected a private config")
			}
			again := runAgentPlan(t, tc.client, dir, "--demo", "--apply")
			after, err := os.Stat(filepath.Join(dir, tc.config))
			if err != nil || !os.SameFile(info, after) || !slices.Equal(again.Files, []agentFile{{tc.skill, "unchanged"}, {tc.config, "unchanged"}}) {
				t.Fatal("repeat rewrote a project file")
			}
			verifyAgentDemo(t, args, p.Tools)
		})
	}
}

// Exercise the parsed arguments over in-memory stdio. No external client,
// executable lookup, network, installed settings or model is involved.
func verifyAgentDemo(t *testing.T, args, advertised []string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	stdin, send := io.Pipe()
	recv, stdout := io.Pipe()
	done := make(chan int, 1)
	var stderr bytes.Buffer
	go func() {
		status := Run(ctx, "test", args, stdin, stdout, &stderr)
		stdout.Close()
		done <- status
	}()
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	session, err := client.Connect(ctx, &mcp.IOTransport{Reader: recv, Writer: send}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	list, err := session.ListTools(ctx, nil)
	if err != nil || len(list.Tools) != len(advertised) {
		t.Fatal("incorrect tool count", err)
	}
	for _, tool := range list.Tools {
		if !slices.Contains(advertised, tool.Name) {
			t.Fatal("unadvertised demo tool", tool.Name)
		}
	}
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "query", Arguments: map[string]any{"sql": "SELECT COUNT(*) FROM orders"}})
	if err != nil || result.IsError || len(result.Content) != 1 || !strings.Contains(result.Content[0].(*mcp.TextContent).Text, `"rows":[["7"]]`) {
		t.Fatal("demo task failed", err)
	}
	send.Close()
	select {
	case code := <-done:
		if code != 0 || stderr.Len() != 0 {
			t.Fatal("unexpected MCP exit")
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}

func TestAgentInitExistingProject(t *testing.T) {
	isolatedCLI(t)
	for _, tc := range []struct{ client, file, snippet, before, merged string }{
		{"codex", ".codex/config.toml", "lazydb-mcp.toml",
			"# do_not_emit\n[mcp_servers.other]\ncommand = 'abc'\n",
			"# do_not_emit\n[mcp_servers.other]\ncommand='abc'\n[mcp_servers.lazydb]\nargs=['mcp','--demo']\ncommand='lazydb'\n"},
		{"claude", ".mcp.json", "lazydb-mcp.json",
			`{"mcpServers":{"other":{"command":"abc","env":{"TOKEN":"do_not_emit"}}}}`,
			`{"mcpServers":{"other":{"command":"abc","env":{"TOKEN":"do_not_emit"}},"lazydb":{"args":["mcp","--demo"],"command":"lazydb"}}}`},
	} {
		t.Run(tc.client, func(t *testing.T) {
			dir := t.TempDir()
			agentFixture(t, dir, tc.file, tc.before)
			p := runAgentPlan(t, tc.client, dir, "--demo", "--apply")
			if len(p.Files) != 3 || p.Files[1].Action != "manual_import" || p.Files[2] != (agentFile{tc.snippet, "create"}) ||
				!strings.Contains(p.Import, tc.snippet) || readAgentFixture(t, dir, tc.file) != tc.before || readAgentFixture(t, dir, tc.snippet) != p.MCPConfig {
				t.Fatal("existing settings changed or missing import instructions")
			}
			if again := runAgentPlan(t, tc.client, dir, "--demo", "--apply"); again.Files[2].Action != "unchanged" {
				t.Fatal("repeat rewrote import snippet")
			}
			agentFixture(t, dir, tc.file, tc.merged)
			p = runAgentPlan(t, tc.client, dir, "--demo", "--apply")
			if p.Import != "" || len(p.Files) != 2 || p.Files[1].Action != "unchanged" || readAgentFixture(t, dir, tc.file) != tc.merged {
				t.Fatal("matching merged entry not recognized")
			}
		})
	}
}

func TestAgentInitTargets(t *testing.T) {
	log := fakeSecretProvider(t, "op://do_not_emit/fixture/url")
	cfg := &config.Config{Connections: []config.Connection{
		{Name: "Leitor São Paulo", Env: "UNSET_AGENT_FIXTURE"},
		{Name: "do_not_emit", SecretRef: "op://do_not_emit/fixture/url"},
	}}
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	p := runAgentPlan(t, "claude", t.TempDir(), "--conn", "Leitor São Paulo", "--apply")
	if got := agentDemoArgs(t, "claude", p.MCPConfig); !slices.Equal(got, []string{"mcp", "--conn", "Leitor São Paulo"}) || !slices.Contains(p.Tools, "query") {
		t.Fatal("wrong profile selection")
	}
	dir := t.TempDir()
	t.Chdir(dir)
	const policy = "scope São Paulo.toml"
	agentFixture(t, dir, policy, "profile='do_not_emit'\nmode='catalog'\ntools=['tables','describe']\ncatalog=[{schema='main',table='do_not_emit'}]\n")
	for _, client := range []string{"codex", "claude"} {
		p = runAgentPlan(t, client, t.TempDir(), "--policy", policy, "--apply")
		if got := agentDemoArgs(t, client, p.MCPConfig); !slices.Equal(got, []string{"mcp", "--policy", filepath.Join(dir, policy)}) ||
			p.Mode != "catalog" || !slices.Equal(p.Tools, []string{"describe", "tables"}) {
			t.Fatal("wrong policy reference or tools")
		}
	}
	agentFixture(t, dir, policy, "profile='do_not_emit'\nmode='reports-only'\ntools=[]\n")
	if p := runAgentPlan(t, "codex", t.TempDir(), "--policy", policy); p.Tools == nil || len(p.Tools) != 0 {
		t.Fatal("empty grant became the default")
	}
	agentFixture(t, dir, policy, `[[connections]]
name="catalog"
profile="do_not_emit"
mode="catalog"
tools=["describe"]
[[connections]]
name="expired"
profile="other"
mode="database-role"
tools=["query"]
expires_at="2000-01-01T00:00:00Z"
`)
	p = runAgentPlan(t, "claude", t.TempDir(), "--discovery", policy)
	if len(p.Connections) != 1 || p.Connections[0].Connection != "catalog" || !slices.Equal(p.Tools, []string{"describe", "list_connections"}) ||
		!slices.Equal(p.Connections[0].Tools, []string{"describe"}) {
		t.Fatal("wrong public discovery scope")
	}
	if _, err := os.Stat(log); !os.IsNotExist(err) {
		t.Fatal("setup invoked the credential provider")
	}
}

// Simulate a competing writer winning the second name after preflight.
func TestAgentInitPublicationConflict(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	const skill = ".claude/skills/lazydb/SKILL.md"
	p := agentPlan{Files: []agentFile{{skill, "create"}, {".mcp.json", "create"}}, MCPConfig: "{}"}
	agentFixture(t, dir, ".mcp.json", "concurrent content")
	if p.publish(t.Context(), root, skill) == nil || readAgentFixture(t, dir, ".mcp.json") != "concurrent content" {
		t.Fatal("overwrote concurrent settings")
	}
	if _, err := root.Lstat(skill); !os.IsNotExist(err) {
		t.Fatal("partial setup left the new skill behind")
	}
}

func TestAgentInitConflicts(t *testing.T) {
	isolatedCLI(t)
	for _, tc := range []struct{ client, path, data string }{
		{"codex", ".codex/config.toml", "[do_not_emit"},
		{"codex", ".codex/config.toml", "mcp_servers = 1"},
		{"codex", ".codex/config.toml", "[mcp_servers.lazydb]\ncommand='do_not_emit'"},
		{"codex", ".codex/config.toml", "[mcp_servers.lazydb]\ncommand='lazydb'\nargs=['mcp','--demo']\nenabled=false"},
		{"claude", ".mcp.json", `{"mcpServers":{"lazydb":{"command":"lazydb","args":["mcp","--conn","do_not_emit"]}}}`},
		{"claude", ".mcp.json", `{"mcpServers":{"lazydb":{"command":"do_not_emit","command":"lazydb","args":["mcp","--demo"]}}}`},
		{"claude", ".mcp.json", `{"mcpServers":{"lazydb":{"command":"lazydb","args":["mcp","--demo"],"env":{"TOKEN":"do_not_emit"}}}}`},
		{"claude", ".mcp.json", `{"mcpServers":null}`},
		{"claude", ".mcp.json", `{"mcp_servers":{"lazydb":{"command":"do_not_emit"}}}`},
		{"claude", ".mcp.json", `{"mcpServers":{}} {}`},
		{"claude", ".mcp.json", strings.Repeat(" ", 1<<20) + "{}"},
		{"claude", ".claude/skills/lazydb/SKILL.md", "do_not_emit"},
		{"codex", "lazydb-mcp.toml", "do_not_emit"},
	} {
		dir := t.TempDir()
		agentFixture(t, dir, tc.path, tc.data)
		if tc.path == "lazydb-mcp.toml" {
			agentFixture(t, dir, ".codex/config.toml", "# other")
		}
		before, _ := os.ReadDir(dir)
		for _, apply := range []bool{false, true} {
			args := []string{"agent", "init", "--client", tc.client, "--demo", "--output-dir", dir}
			if apply {
				args = append(args, "--apply")
			}
			_, msg := run(t, "", 1, args...)
			after, _ := os.ReadDir(dir)
			if !json.Valid([]byte(msg)) || strings.Contains(msg, "do_not_emit") || len(before) != len(after) || readAgentFixture(t, dir, tc.path) != tc.data {
				t.Fatal("conflict leaked or modified project files")
			}
		}
	}
}

func TestAgentInitDirectoryAndCancellation(t *testing.T) {
	isolatedCLI(t)
	dir := t.TempDir()
	args := []string{"agent", "init", "--client", "codex", "--demo", "--apply", "--output-dir"}
	home, _ := os.UserHomeDir()
	run(t, "", 1, append(args, home)...)
	run(t, "", 1, append(args, filepath.Join(dir, "missing"))...)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if status := Run(ctx, "test", append(args, dir), nil, io.Discard, io.Discard); status != 1 {
		t.Fatal("accepted cancelled setup")
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
		t.Fatal("unexpected files")
	}
	if runtime.GOOS == "windows" {
		return
	}
	outside := t.TempDir()
	if err := os.Mkdir(filepath.Join(outside, "child"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "child"), filepath.Join(dir, "linked")); err != nil {
		t.Fatal(err)
	}
	run(t, "", 1, append(args, dir+"/linked/..")...)
	run(t, "", 1, append(args, dir+"/linked")...)
	for _, link := range []string{".agents", ".codex", ".codex/config.toml", ".agents/skills/lazydb/SKILL.md"} {
		project, outside := t.TempDir(), t.TempDir()
		path := filepath.Join(project, link)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, path); err != nil {
			t.Fatal(err)
		}
		run(t, "", 1, append(args, project)...)
		if files, err := os.ReadDir(outside); err != nil || len(files) != 0 {
			t.Fatal("wrote through symlink")
		}
	}
}

func TestAgentInitInvalidSelectors(t *testing.T) {
	isolatedCLI(t)
	dir := t.TempDir()
	agentFixture(t, dir, "invalid.toml", "do_not_emit = true")
	agentFixture(t, dir, "expired.toml", "profile='reader'\nmode='catalog'\ntools=['tables']\nexpires_at='2000-01-01T00:00:00Z'")
	for _, flags := range [][]string{
		{}, {"--demo=false"}, {"--demo", "--demo"}, {"--demo", "--apply=false"}, {"--demo", "--client", "codex"},
		{"--demo", "--format=csv"}, {"--demo", "--conn=do_not_emit"}, {"--demo", "--dsn=do_not_emit"},
		{"--demo", "--grant=do_not_emit"}, {"--demo", "--tool=query"}, {"--demo", "--apply=do_not_emit"},
		{"--conn=do_not_emit"}, {"--conn=postgres://do_not_emit"}, {"--policy=-"}, {"--discovery=do_not_emit"},
		{"--policy", filepath.Join(dir, "invalid.toml")}, {"--policy", filepath.Join(dir, "expired.toml")},
		{"--policy", filepath.Join(dir, "${do_not_emit}")}, {"--demo", "--sqlite", "do_not_emit"}, {"--unknown=do_not_emit"},
	} {
		args := []string{"agent", "init", "--client", "claude", "--output-dir", dir, "--apply"}
		_, msg := run(t, "", 2, append(args, flags...)...)
		if !json.Valid([]byte(msg)) || strings.Contains(msg, "do_not_emit") {
			t.Fatalf("unsafe selector diagnostic for %q", flags)
		}
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 2 {
		t.Fatal("invalid selectors changed the project")
	}
}
