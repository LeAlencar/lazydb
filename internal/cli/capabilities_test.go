package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func inspectCapabilities(t *testing.T, flags ...string) capabilityInfo {
	t.Helper()
	out, _ := run(t, "", 0, append([]string{"capabilities", "--json"}, flags...)...)
	checkHelpSchema(t, readCommandHelp(t, "capabilities").Forms[0].Result, out, true)
	var info capabilityInfo
	if err := json.Unmarshal([]byte(out), &info); err != nil || info.SchemaVersion != 1 || info.Version != "test" ||
		!info.Offline || info.DatabasePrivileges != "unknown" || info.ScopedHelp != scopedHelpSyntax ||
		info.MCP.Tools == nil || info.MCP.RequiresApproval == nil || !slices.IsSorted(info.MCP.Tools) {
		t.Fatal("invalid capability result", err)
	}
	for _, private := range []string{"private_", "PRIVATE_", "ticket-42", testSecretRef, opItem, "SELECT ", "dsn-", "do_not_emit"} {
		if strings.Contains(out, private) {
			t.Fatal("private metadata in capability output")
		}
	}
	return info
}

func capabilityFile(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "private_policy.toml")
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func checkCapabilityTools(t *testing.T, info capabilityInfo, session *mcp.ClientSession) {
	t.Helper()
	list, err := session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range list.Tools {
		names = append(names, tool.Name)
	}
	slices.Sort(names)
	if !slices.Equal(names, info.MCP.Tools) {
		t.Fatalf("MCP tools %v, capabilities %v", names, info.MCP.Tools)
	}
}

func TestCapabilitiesDrivers(t *testing.T) {
	isolatedKeyringCLI(t)
	t.Setenv("PRIVATE_URL", db.DemoDSN)
	cfg := config.Config{
		Connections: []config.Connection{
			{Name: "private_env", Env: "PRIVATE_URL", Driver: "mysql"},
			{Name: "private_ring", Keyring: "dsn-" + strings.Repeat("a", 32)},
			{Name: "private_local", Driver: "sqlite", Database: filepath.Join(t.TempDir(), "private_missing.db")},
			{Name: "private_server", Driver: "clickhouse", Host: "private_host", Port: 8443, Database: "private_db", Username: "private_user", Password: "private_password"},
		},
		Clients: []config.Client{{Name: "private_client", Profiles: []string{"private_local"}, Aliases: config.ClientAliases{"dev": "private_local"}}},
	}
	if err := config.Save(&cfg); err != nil {
		t.Fatal(err)
	}
	b := inspectCapabilities(t)
	if b.Target != nil || b.MCP.Source != "default" || b.MCP.Limits.DefaultLimit != 20 || b.MCP.Limits.MaxLimit != db.MaxPageSize ||
		b.MCP.Limits.MaxResultBytes != 1<<20 || b.MCP.Limits.TimeoutMS != 15000 || len(b.MCP.RequiresApproval) != 0 ||
		!b.CLI.QueryReadOnly || b.CLI.QueryMaxLimit != maxQueryLimit || b.CLI.QueryDefaultLimit != defaultLimit ||
		slices.Contains(b.CLI.Drivers, "duckdb") != db.DuckDBAvailable || slices.Contains(b.CLI.QueryPagingDrivers, "clickhouse") {
		t.Fatal("wrong build or target defaults")
	}
	for _, cmd := range commands {
		if !slices.Contains(b.CLI.Commands, cmd.Name) {
			t.Fatalf("missing %q", cmd.Name)
		}
	}
	for _, name := range []string{"private_env", "private_ring"} {
		target := inspectCapabilities(t, "--conn", name).Target
		if target == nil || target.Driver != "unknown" || target.Explain != nil || target.QueryPaging != nil {
			t.Fatal("inferred a driver from an external URL")
		}
	}
	for _, flags := range [][]string{{"--demo"}, {"--conn", "private_client/dev"}, {"--conn", "private_server"}} {
		target := inspectCapabilities(t, flags...).Target
		if target == nil || target.Explain == nil || target.QueryPaging == nil || target.Driver == "unknown" ||
			*target.Explain != (target.Driver == "sqlite") || *target.QueryPaging != (target.Driver != "clickhouse") {
			t.Fatal("wrong driver-specific features")
		}
	}
}

func TestCapabilitiesOfflinePolicyAndGrant(t *testing.T) {
	log := fakeOP(t)
	run(t, "", 0, "connections", "add", "reader", "--secret-ref", testSecretRef)
	run(t, "", 0, "connections", "add", "private_fields", "--op-item", opItem, "--op-driver", "mysql")
	if target := inspectCapabilities(t, "--conn", "private_fields").Target; target.Driver != "mysql" || *target.Explain || !*target.QueryPaging {
		t.Fatal("expected explicit field mapping driver")
	}
	before := inspectCapabilities(t, "--conn", "reader")
	path := capabilityFile(t, `profile='reader'
mode='catalog'
tools=['tables','describe']
catalog=[{schema='private_schema', table='private_table'}]
[limits]
max_rows=3
max_bytes=2048
timeout_ms=3000`)
	after := inspectCapabilities(t, "--policy", path, "--timeout", "500ms")
	if before.Target.Driver != "unknown" || after.Target != nil || !reflect.DeepEqual(before.CLI, after.CLI) ||
		after.MCP.Source != "policy" || after.MCP.Mode != "catalog" || !slices.Equal(after.MCP.Tools, []string{"describe", "tables"}) ||
		after.MCP.Limits.DefaultLimit != 3 || after.MCP.Limits.MaxLimit != 3 || after.MCP.Limits.MaxResultBytes != 2048 || after.MCP.Limits.TimeoutMS != 500 {
		t.Fatal("MCP restrictions missing or applied to CLI")
	}
	deny := capabilityFile(t, "profile='reader'\nmode='catalog'\ntools=[]")
	if got := inspectCapabilities(t, "--policy", deny); len(got.MCP.Tools) != 0 {
		t.Fatal("empty tool list restored defaults")
	}
	g := createTestGrant(t)
	grant := inspectCapabilities(t, "--grant", g.ID).MCP
	if grant.Source != "grant" || grant.ExpiresAt != g.ExpiresAt.Format(time.RFC3339Nano) ||
		grant.Limits.MaxLimit != 2 || grant.Limits.TimeoutMS != 2000 || grant.Limits.MaxResultBytes != 512 || !slices.Equal(grant.Tools, g.Tools) {
		t.Fatal("inaccurate grant description")
	}
	run(t, "", 0, "grants", "revoke", g.ID)
	_, msg := run(t, "", 2, "capabilities", "--grant", g.ID, "--json")
	if strings.Contains(msg, g.ID) || !strings.Contains(msg, "permission_denied") {
		t.Fatal("revoked grant was not denied privately")
	}
	if _, err := os.Stat(log); !os.IsNotExist(err) {
		t.Fatal("offline inspection contacted the provider")
	}
}

func TestCapabilitiesReports(t *testing.T) {
	isolatedCLI(t)
	t.Setenv("PRIVATE_URL", db.DemoDSN)
	run(t, "", 0, "connections", "add", "reader", "--env", "PRIVATE_URL")
	dir := grantOutputDir(t)
	saveReportSQL(t, "private_report", "SELECT 1 AS private_label")
	path := capabilityFile(t, fmt.Sprintf(`profile='reader'
mode='reports-only'
tools=['run_report','list_reports']
reports=['private_report']
limits.max_rows=2
limits.max_bytes=65536
[output]
directory=%q
formats=['xlsx']
max_rows=50
max_bytes=32768
masks=[{report='private_report',columns=['private_label']}]`, dir))
	info := inspectCapabilities(t, "--policy", path).MCP
	if info.Mode != "reports-only" || !slices.Equal(info.Tools, []string{"list_reports", "run_report"}) ||
		info.Output == nil || !info.Output.Masked || !slices.Equal(info.Output.Formats, []string{"xlsx"}) ||
		info.Output.MaxRows != 2 || info.Output.MaxBytes != 32768 || info.Limits.MaxCombinedBytes != 65536 || info.Limits.MaxLimit != 0 {
		t.Fatal("wrong report grant or effective output limits")
	}
	out, _ := run(t, "", 0, "grants", "create", "--conn", "reader", "--report", "private_report", "--task", "private_task",
		"--ttl", "5m", "--output-dir", dir, "--output-format", "csv", "--mask", "private_label")
	var result struct{ Grant struct{ ID string } }
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		t.Fatal(err)
	}
	id := result.Grant.ID
	grant := inspectCapabilities(t, "--grant", id)
	checkCapabilityTools(t, grant, liveGrantCLI(t, id))
	saveReportSQL(t, "private_report", "SELECT 2 AS private_label")
	_, msg := run(t, "", 2, "capabilities", "--grant", id, "--json")
	if !strings.Contains(msg, "permission_denied") || strings.Contains(msg, id) {
		t.Fatal("changed report grant was not denied")
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatal("inspection wrote report files")
	}
}

func TestCapabilitiesDenied(t *testing.T) {
	isolatedCLI(t)
	t.Setenv("LAZYDB_DSN", db.DemoDSN)
	run(t, "", 0, "connections", "add", "reader", "--env", "PRIVATE_UNSET")
	const base = "profile='private_missing'\nmode='catalog'\ntools=['tables']\n"
	for _, tc := range []struct{ flag, input, code string }{
		{"--conn", "private_missing", "invalid_profile"},
		{"--policy", capabilityFile(t, base), "invalid_profile"},
		{"--policy", capabilityFile(t, base+"expires_at='2000-01-01T00:00:00Z'"), "permission_denied"},
		{"--policy", capabilityFile(t, base+"private_key='private_value'"), "invalid_input"},
		{"--policy", capabilityFile(t, "profile='reader'\nmode='reports-only'\ntools=['list_reports']\nreports=['private_missing']"), "invalid_input"},
		{"--discovery", capabilityFile(t, base), "invalid_input"},
		{"--grant", "private_missing", "permission_denied"},
	} {
		_, msg := run(t, "", 2, "capabilities", tc.flag, tc.input, "--json")
		if strings.Contains(msg, "private_") || !strings.Contains(msg, tc.code) {
			t.Fatal(msg)
		}
	}
	synctest.Test(t, func(t *testing.T) {
		g := createTestGrant(t)
		time.Sleep(time.Until(g.ExpiresAt))
		_, msg := run(t, "", 2, "capabilities", "--grant", g.ID, "--json")
		if strings.Contains(msg, g.ID) || !strings.Contains(msg, "permission_denied") {
			t.Fatal("grant still available at its expiry")
		}
	})
}

func TestCapabilitiesEmptyDiscovery(t *testing.T) {
	isolatedHelpCLI(t) // Discovery must work even with an unreadable profile inventory.
	path := capabilityFile(t, "[[connections]]\nname='private_empty'\nprofile='private_profile'\nmode='catalog'\ntools=[]")
	got := inspectCapabilities(t, "--discovery", path).MCP
	if got.Connections == nil || len(got.Connections) != 0 || !slices.Equal(got.Tools, []string{"list_connections"}) {
		t.Fatal("empty discovery must expose only list_connections")
	}
}
