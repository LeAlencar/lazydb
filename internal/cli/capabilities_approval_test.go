//go:build linux || darwin

package cli

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Compare the offline view with tools/list on the same reviewed launch.
// No operator is listening and no saved URL exists.
func TestCapabilitiesApproval(t *testing.T) {
	isolatedCLI(t)
	run(t, "", 0, "connections", "add", "reader", "--env", "PRIVATE_UNSET")
	inbox := grantOutputDir(t)
	inspect := func(flags ...string) (capabilityInfo, *mcp.ClientSession) {
		t.Helper()
		info := inspectCapabilities(t, append([]string{"--require-approval", inbox}, flags...)...)
		session, _ := approvalSession(t, inbox, flags...)
		checkCapabilityTools(t, info, session)
		return info, session
	}
	info, _ := inspect("--demo")
	if !slices.Equal(info.MCP.RequiresApproval, []string{"query"}) {
		t.Fatal("metadata must not require approval")
	}
	saveReportSQL(t, "private_report", "SELECT 1 AS private_label")
	policy := capabilityFile(t, fmt.Sprintf(`profile='reader'
mode='reports-only'
tools=['list_reports','run_report']
reports=['private_report']
[output]
directory=%q
formats=['csv']
max_rows=10
max_bytes=4096
masks=[{report='private_report',columns=['private_label']}]`, grantOutputDir(t)))
	info, _ = inspect("--policy", policy)
	if !slices.Equal(info.MCP.RequiresApproval, []string{"run_report"}) || !slices.Equal(info.MCP.Tools, []string{"list_reports", "run_report"}) {
		t.Fatal("wrong report permissions")
	}

	dir := grantOutputDir(t)
	g := sqlExportGrant(t, dir, "5m", "65536")
	_, msg := run(t, "", 2, "capabilities", "--grant", g.ID, "--json")
	if !strings.Contains(msg, "permission_denied") || !strings.Contains(msg, "--require-approval") || strings.Contains(msg, g.ID) {
		t.Fatal("missing mandatory approval not reported")
	}
	info, _ = inspect("--grant", g.ID)
	if !slices.Equal(info.MCP.RequiresApproval, []string{"propose_export"}) || !slices.Equal(info.MCP.Tools, info.MCP.RequiresApproval) ||
		info.MCP.Output == nil || !info.MCP.Output.Masked || info.MCP.Output.MaxRows != 2 {
		t.Fatal("wrong SQL export restrictions")
	}
	noSQLExportFiles(t, dir)

	path := capabilityFile(t, `[[connections]]
name="sales"
profile="private_reader"
mode="database-role"
tools=["query","tables"]
limits.max_rows=2
[[connections]]
name="catalog"
profile="private_metadata"
mode="catalog"
tools=["tables"]
limits.max_rows=1
[[connections]]
name="private_revoked"
profile="private_old"
mode="database-role"
tools=["ping"]
expires_at="2000-01-01T00:00:00Z"
[[connections]]
name="private_empty"
profile="private_hidden"
mode="catalog"
tools=[]`)
	info, s := inspect("--discovery", path)
	result, err := s.CallTool(t.Context(), &mcp.CallToolParams{Name: "list_connections"})
	if err != nil || result.IsError {
		t.Fatal("list_connections failed", err)
	}
	var listed struct {
		Connections []struct {
			Name  string
			Tools []string
		}
	}
	data, err := json.Marshal(result.StructuredContent)
	got := info.MCP.Connections
	if err != nil || json.Unmarshal(data, &listed) != nil || info.MCP.Source != "discovery" ||
		len(got) != 2 || len(listed.Connections) != 2 || got[0].Limits.MaxLimit != 1 || got[1].Limits.MaxLimit != 2 ||
		!slices.Equal(info.MCP.RequiresApproval, []string{"query"}) {
		t.Fatal("missing or inaccurate discovery scope")
	}
	for i, conn := range listed.Connections {
		if conn.Name != got[i].Name || !slices.Equal(conn.Tools, got[i].Tools) {
			t.Fatal("capabilities differ from live public grants")
		}
	}
}
