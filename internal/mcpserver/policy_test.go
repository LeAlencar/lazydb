package mcpserver

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lealencar/lazydb/internal/db"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func writePolicy(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "private_value.toml")
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func loadPolicy(t *testing.T, body string) *Policy {
	t.Helper()
	p, err := LoadPolicy(writePolicy(t, body))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestPolicyFailsClosed(t *testing.T) {
	const restricted = "profile='private_value'\nmode='catalog'\n"
	const base = restricted + "tools=['tables']\n"
	for _, body := range []string{
		"", restricted, "mode='catalog'\ntools=[]", "profile='x'\ntools=[]",
		"profile='x'\nmode='typo'\ntools=[]", restricted + "tools=['query']",
		restricted + "tools=['tables','tables']", restricted + "tools=['new_capability']",
		base + "tools=[]", base + "TOOLS=[]", base + "toolſ=[]", base + "password='private_value'",
		base + "reports=['../private_value']", base + "reports=['x','x']",
		base + "catalog=[{table='orders'}]", base + "catalog=[{table='orders',schema='main',role='private_value'}]",
		base + "catalog=[{table='x',schema='s'},{table='x',schema='s'}]",
		"profile='x'\nmode='database-role'\ntools=['query']\ncatalog=[]",
		restricted + "tools=['propose_export']",
		"profile='x'\nmode='database-role'\ntools=['query','propose_export']",
		"profile='x'\nmode='reports-only'\ntools=['propose_export']",
		"profile='x'\nmode='reports-only'\ntools=['query']",
		"profile='x'\nmode='reports-only'\ntools=['tables']",
		base + strings.Repeat(" ", maxBytes),
	} {
		if p, err := LoadPolicy(writePolicy(t, body)); p != nil || err != errPolicy {
			t.Fatalf("accepted invalid policy or returned unsafe error: %.120s, %v", body, err)
		}
	}
}

func assertTools(t *testing.T, s *mcp.ClientSession, want ...string) {
	t.Helper()
	result, err := s.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, tool := range result.Tools {
		got = append(got, tool.Name)
	}
	slices.Sort(got)
	if !slices.Equal(got, want) || strings.Contains(s.InitializeResult().Instructions, "query") {
		t.Fatalf("tools %v, want %v, instructions %s", got, want, s.InitializeResult().Instructions)
	}
}

func deniedTool(t *testing.T, s *mcp.ClientSession, tool string) {
	t.Helper()
	_, err := s.CallTool(t.Context(), &mcp.CallToolParams{Name: tool, Arguments: args{"sql": "SELECT private_value"}})
	if err == nil || strings.Contains(err.Error(), "private_value") || strings.Contains(err.Error(), tool) {
		t.Fatalf("unsafe denial of %q: %v", tool, err)
	}
}

func TestPolicyIsolation(t *testing.T) {
	left := loadPolicy(t, `profile="one"
mode="catalog"
tools=["tables","describe","context","join","schemas","ping"]
catalog=[{schema="main",table="orders"}]
reports=["one_report"]`)
	right := loadPolicy(t, `profile="two"
mode="database-role"
tools=["query"]
reports=["two_report"]`)
	if left.Profile() != "one" || !left.reports["one_report"] || right.reports["one_report"] || left.reports["two_report"] {
		t.Fatal("profile or report grants crossed sessions")
	}
	a, _ := connectPolicy(t, demo(t), time.Second, left)
	b, _ := connectPolicy(t, demo(t), time.Second, right)
	assertTools(t, a, "context", "describe", "join", "ping", "schemas", "tables")
	assertTools(t, b, "query")
	deniedTool(t, a, "query")
	deniedTool(t, b, "tables")
	if got := call(t, b, "query", args{"sql": "SELECT id FROM orders ORDER BY id", "page": true, "limit": 1}, false); !strings.Contains(got, "next_page_token") {
		t.Fatal("expected a page for approved query tool")
	}
	deniedTool(t, a, "private_value")
	if got := call(t, b, "query", args{"sql": "SELECT 42"}, false); !strings.Contains(got, `[["42"]]`) {
		t.Fatal(got)
	}
	if got := call(t, a, "tables", args{"limit": 1}, false); got != `{"tables":[{"is_view":false,"name":"orders","schema":"main"}],"truncated":false}` {
		t.Fatal(got)
	}
	if got := call(t, a, "tables", args{"offset": 1}, false); got != `{"tables":[],"truncated":false}` {
		t.Fatal(got)
	}
	call(t, a, "tables", args{"schema": "MAIN"}, true)
	call(t, a, "describe", args{"table": "Orders"}, true)
	call(t, a, "describe", args{"table": "customers"}, true)
	call(t, a, "context", args{"table": "customers"}, true)
	call(t, a, "join", args{"from": "orders", "to": "main.customers"}, true)
	for _, tool := range []string{"describe", "context"} {
		got := call(t, a, tool, args{"table": "orders"}, false)
		if strings.Contains(got, "customers") || !strings.Contains(got, `"foreign_keys":[]`) || tool == "context" && !strings.Contains(got, `"total_tables":1`) {
			t.Fatal(got)
		}
	}
}

func TestPolicyReportsOnlyAndEmptyCatalog(t *testing.T) {
	p := loadPolicy(t, "profile='x'\nmode='reports-only'\ntools=[]\nreports=['approved']")
	s, _ := connectPolicy(t, demo(t), time.Second, p)
	assertTools(t, s)
	deniedTool(t, s, "query")
	deniedTool(t, s, "run_report")
	p = loadPolicy(t, "profile='x'\nmode='catalog'\ntools=['schemas','tables','ping']")
	s, _ = connectPolicy(t, demo(t), time.Second, p)
	for _, tool := range []string{"ping", "tables", "schemas"} {
		if got := call(t, s, tool, args{}, false); strings.Contains(got, "main") || strings.Contains(got, "orders") {
			t.Fatal(got)
		}
	}
}

// Simulate role changes while the client and database connection stay open.
type changingRole struct {
	db.Backend
	revoked     atomic.Bool
	unavailable atomic.Bool
}

func (b *changingRole) ListTables(ctx context.Context, schema string) ([]db.TableInfo, error) {
	if b.unavailable.Load() {
		return nil, errors.New("private_value")
	}
	tables, err := b.Backend.ListTables(ctx, schema)
	if b.revoked.Load() {
		tables = slices.DeleteFunc(tables, func(t db.TableInfo) bool { return t.Name == "customers" })
	}
	return tables, err
}

func (b *changingRole) Incoming(ctx context.Context, schema, table string) ([]db.ForeignKey, error) {
	return db.Incoming(ctx, b.Backend, schema, table)
}

func TestPolicyRechecksVisibleTables(t *testing.T) {
	b := &changingRole{Backend: demo(t)}
	p := loadPolicy(t, `profile="reader"
mode="catalog"
tools=["describe","context","join"]
catalog=[{schema="main",table="orders"},{schema="main",table="customers"}]`)
	s, _ := connectPolicy(t, b, time.Second, p)
	join := args{"from": "customers", "to": "orders"}
	call(t, s, "join", join, false)
	if got := call(t, s, "context", args{"table": "customers"}, false); !strings.Contains(got, `"total_tables":2`) {
		t.Fatal(got)
	}
	b.revoked.Store(true)
	call(t, s, "join", join, true)
	call(t, s, "describe", args{"table": "customers"}, true)
	if got := call(t, s, "context", args{"table": "orders"}, false); strings.Contains(got, "customers") {
		t.Fatal(got)
	}
	b.unavailable.Store(true)
	call(t, s, "describe", args{"table": "orders"}, true)
}
