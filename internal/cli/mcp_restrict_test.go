package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/mcpserver"
)

func TestMCPRestrictClientCLI(t *testing.T) {
	isolatedCLI(t)
	t.Setenv("PATH", t.TempDir())
	cfg := &config.Config{
		Connections: []config.Connection{{Name: "reader", Env: "PRIVATE_URL"}, {Name: "warehouse", Env: "UNSET_URL", Production: true}, {Name: "archive", Env: "SOUTH_URL"}},
		Clients: []config.Client{
			{Name: "North", Profiles: []string{"reader", "warehouse"}, Aliases: config.ClientAliases{"test": "reader", "prod": "warehouse"}},
			{Name: "South", Profiles: []string{"archive"}, Aliases: config.ClientAliases{"test": "archive"}},
		},
	}
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	const north = `[[connections]]
name="one"
profile="reader"
mode="catalog"
tools=["tables","describe"]
catalog=[{schema="main",table="orders"}]
[[connections]]
name="two"
profile="warehouse"
mode="database-role"
tools=["query","tables"]
`
	const south = `[[connections]]
name="one"
profile="archive"
mode="database-role"
tools=["query"]
`
	const recipe = `version=1
mode="database-role"
tools=["query","tables","ping"]`
	src, rules, dir := capabilityFile(t, north), capabilityFile(t, recipe), grantOutputDir(t)
	cmd := []string{"mcp", "restrict", "North", "--discovery", src, "-f", rules, "--output-dir", dir}
	_, msg := run(t, "", 2, append(cmd, "--dry-run", "--json")...)
	if !strings.Contains(msg, "--allow-production") || strings.Contains(msg, "warehouse") {
		t.Fatal("missing production guard or exposed target", msg)
	}
	base := append(cmd, "--allow-production")
	out, _ := run(t, "", 0, append(base, "--dry-run", "--json")...)
	form := readCommandHelp(t, "mcp restrict").Forms[0]
	checkHelpSchema(t, form.Result, out, true)
	var plan mcpserver.ClientPolicyReview
	if json.Unmarshal([]byte(out), &plan) != nil || plan.Applied || len(plan.Connections) != 2 || len(plan.ReviewID) != 64 ||
		plan.Connections[0].RawQuery || !plan.Connections[1].RawQuery ||
		plan.Connections[0].Production || !plan.Connections[1].Production || plan.Connections[0].Mode != "catalog" ||
		!slices.Equal(plan.Connections[0].Tools, []string{"tables"}) || !slices.Equal(plan.Connections[1].Tools, []string{"query", "tables"}) ||
		!strings.Contains(plan.Notice, "database role") || !strings.Contains(plan.Notice, "metadata only") {
		t.Fatal("incorrect effective scope", out)
	}
	table, _ := run(t, "", 0, append(base, "--dry-run", "--format", "table")...)
	if !strings.Contains(table, "--review-id "+plan.ReviewID) || !strings.Contains(table, "orders") || strings.Contains(out+table, "PRIVATE_URL") || strings.Contains(out+table, dir) {
		t.Fatal("unsafe or incomplete review")
	}
	apply := append(base, "--apply", "--review-id", plan.ReviewID, "--json")
	run(t, "", 2, append(cmd, "--apply", "--review-id", plan.ReviewID)...)
	cfg.Clients[0].Aliases["test"] = "warehouse"
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	run(t, "", 2, apply...)
	cfg.Clients[0].Aliases["test"] = "reader"
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	for _, file := range [][2]string{{src, north}, {rules, recipe}} {
		if err := os.WriteFile(file[0], []byte(strings.Replace(file[1], "query", "schemas", 1)), 0600); err != nil {
			t.Fatal(err)
		}
		run(t, "", 2, apply...)
		if err := os.WriteFile(file[0], []byte(file[1]), 0600); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var stdout, stderr bytes.Buffer
	if Run(ctx, "test", apply, nil, &stdout, &stderr) != 1 || stdout.Len() != 0 {
		t.Fatal("canceled policy saved")
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
		t.Fatal("failed review created files")
	}
	before := readProfileConfig(t)
	receipt, _ := run(t, "", 0, apply...)
	if receipt != strings.Replace(out, `"applied":false`, `"applied":true`, 1) || readProfileConfig(t) != before {
		t.Fatal("apply changed profile settings or scope")
	}
	installed := filepath.Join(dir, "discovery.toml")
	info := inspectCapabilities(t, "--discovery", installed)
	if len(info.MCP.Connections) != 2 || !slices.Equal(info.MCP.Connections[0].Tools, plan.Connections[0].Tools) ||
		!slices.Equal(info.MCP.Connections[1].Tools, plan.Connections[1].Tools) {
		t.Fatal("preview and discovery differ")
	}
	// The recipe can be shared, the approved targets and reviewed ID cannot.
	other := []string{"mcp", "restrict", "South", "--discovery", capabilityFile(t, south), "-f", rules, "--output-dir", grantOutputDir(t)}
	run(t, "", 2, append(other, "--apply", "--review-id", plan.ReviewID)...)
	southPlan, _ := run(t, "", 0, append(other, "--dry-run", "--json")...)
	if !strings.Contains(southPlan, "archive") || strings.Contains(southPlan, "warehouse") {
		t.Fatal("clients shared a grant")
	}
	other[2] = "North"
	run(t, "", 2, append(other, "--dry-run")...)
	if err := os.WriteFile(installed, []byte("do_not_emit"), 0600); err != nil {
		t.Fatal(err)
	}
	_, msg = run(t, "", 2, apply...)
	if data, err := os.ReadFile(installed); err != nil || string(data) != "do_not_emit" || strings.Contains(msg, "do_not_emit") {
		t.Fatal("replaced or exposed a conflicting file")
	}
}
