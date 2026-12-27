package mcpserver

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const discoveryGrants = `[[connections]]
name = "catalog"
profile = "private_value_A"
mode = "catalog"
tools = ["tables", "describe", "context", "schemas", "ping"]
catalog = [{schema = "main", table = "orders"}]
[connections.limits]
max_rows = 1

[[connections]]
name = "sales"
profile = "private_value_B"
mode = "database-role"
tools = ["query", "tables"]
[connections.limits]
max_rows = 2
max_bytes = 512
`

func discoverySession(t *testing.T, parent context.Context, body string) (*mcp.ClientSession, context.CancelFunc) {
	t.Helper()
	d, err := LoadDiscovery(writePolicy(t, body))
	if err != nil {
		t.Fatal(err)
	}
	return connectStdio(t, parent, func(ctx context.Context, in io.Reader, out io.Writer) error {
		return d.Serve(ctx, "test", 5*time.Second, in, out)
	})
}

func TestDiscoveryPolicy(t *testing.T) {
	const first = "[[connections]]\nname='first'\nprofile='reader'\nmode='catalog'\ntools=['ping']\n"
	const second = "[[connections]]\nname='second'\nprofile='other'\nmode='database-role'\n"
	for _, body := range []string{
		"", "connections=[]", queryGrant, "profile='private_value'\n" + first,
		first + first, first + second, first + second + "tools=['list_connections']",
		first + second + "tools=[]\ncatalog=[]", first + second + "tools=['query']\nlimits.timeout_ms=0",
		first + second + "tools=['query']\nlimits.max_rows=0", first + second + "tools=['query']\nlimits.max_bytes=0",
		first + second + "tools=['query']\npassword='private_value'", first + "TOOLS=['ping']",
		strings.Replace(first, "name='first'", "Name='first'", 1),
		strings.Replace(first, "name='first'", "", 1),
		strings.Replace(first, "first", "postgres://private_value", 1),
		strings.Replace(first, "first", " first", 1),
		strings.Replace(first, "ping", "query", 1),
		first + strings.Replace(second, "second", "FIRST", 1) + "tools=['query']",
		first + strings.Replace(second, "other", "reader", 1) + "tools=['query']",
	} {
		if d, err := LoadDiscovery(writePolicy(t, body)); d != nil || err != errPolicy {
			t.Fatalf("invalid discovery policy: %.140q, %v", body, err)
		}
	}
	if p, err := LoadPolicy(writePolicy(t, discoveryGrants)); err != errPolicy || p != nil {
		t.Fatal("multi-profile policy accepted by single-target server")
	}
}

func isolatedDiscovery(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	for _, key := range []string{"HOME", "XDG_CONFIG_HOME", "APPDATA", "USERPROFILE"} {
		t.Setenv(key, dir)
	}
	t.Setenv("LAZYDB_DSN", db.DemoDSN)
}

func discoveryDatabases(t *testing.T) *config.Config {
	t.Helper()
	cfg := &config.Config{}
	for _, label := range []string{"A", "B"} {
		path := filepath.Join(t.TempDir(), "private_value.sqlite")
		conn, err := sql.Open("sqlite", path)
		if err != nil {
			t.Fatal(err)
		}
		_, err = conn.Exec(`CREATE TABLE hidden (id INTEGER PRIMARY KEY);
CREATE TABLE orders (id INTEGER PRIMARY KEY, source TEXT, secret TEXT, email TEXT, ref INTEGER REFERENCES hidden(id));
INSERT INTO orders (source, secret, email) VALUES (?, 'secret1', 'email1'), (?, 'secret2', 'email2'), (?, 'secret3', 'email3')`, label, label, label)
		if closeErr := conn.Close(); err != nil || closeErr != nil {
			t.Fatal(err, closeErr)
		}
		cfg.AddConnection(config.Connection{Name: "private_value_" + label, Driver: "sqlite", Database: path})
	}
	cfg.AddConnection(config.Connection{Name: "private_value_ungranted", Env: "LAZYDB_DSN"})
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestDiscoveryOfflineAndGrantRouting(t *testing.T) {
	isolatedDiscovery(t)
	// No config file yet. Listing must not resolve or cache unavailable profiles.
	s, _ := discoverySession(t, t.Context(), discoveryGrants)
	assertTools(t, s, "context", "describe", "list_connections", "ping", "query", "schemas", "tables")
	list, err := s.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range list.Tools {
		raw, err := json.Marshal(tool.InputSchema)
		var schema struct{ Required []string }
		if err != nil || json.Unmarshal(raw, &schema) != nil || slices.Contains(schema.Required, "connection") != (tool.Name != "list_connections") || bytes.Contains(raw, []byte("private_value")) {
			t.Fatalf("invalid schema for %s: %s", tool.Name, raw)
		}
	}
	const public = `{"connections":[{"name":"catalog","tools":["context","describe","ping","schemas","tables"]},{"name":"sales","tools":["query","tables"]}]}`
	if got := call(t, s, "list_connections", args{}, false); got != public {
		t.Fatal(got)
	}
	call(t, s, "list_connections", args{"connection": "catalog"}, true)
	for _, input := range []args{{}, {"connection": nil}, {"connection": " "}, {"connection": "CATALOG"}, {"connection": "private_value_A"}, {"connection": "catalog"}, {"connection": "sales"}} {
		if got := call(t, s, "tables", input, true); got != errDenied.Error() {
			t.Fatal(got)
		}
	}
	checkToolError(t, s, "tables", args{"connection": "catalog", "limit": 2}, "invalid_input", "correct_input")
	cfg := discoveryDatabases(t)
	for _, input := range []args{{"connection": "private_value_ungranted"}, {"connection": "unknown"}, {"connection": "catalog"}} {
		input["sql"] = "SELECT 1"
		checkToolError(t, s, "query", input, "permission_denied", "check_permissions")
		if got := call(t, s, "query", input, true); got != errDenied.Error() {
			t.Fatal(got)
		}
	}
	for _, key := range []string{"profile", "conn", "dsn", "path", "Connection"} {
		call(t, s, "tables", args{"connection": "catalog", key: "private_value"}, true)
	}
	for _, raw := range []string{`{"connection":"catalog","connection":"sales"}`, `{"connection":"sales","connec\u0074ion":"sales"}`} {
		r, err := s.CallTool(t.Context(), &mcp.CallToolParams{Name: "tables", Arguments: json.RawMessage(raw)})
		if err != nil || !r.IsError || r.StructuredContent != nil {
			t.Fatalf("ambiguous selector: %v %v", r, err)
		}
	}
	if got := call(t, s, "tables", args{"connection": "catalog"}, false); got != `{"tables":[{"is_view":false,"name":"orders","schema":"main"}],"truncated":false}` {
		t.Fatal(got)
	}
	if got := call(t, s, "describe", args{"connection": "catalog", "table": "orders"}, false); strings.Contains(got, "hidden") {
		t.Fatal(got)
	}
	call(t, s, "describe", args{"connection": "catalog", "table": "hidden"}, true)
	// A duplicate saved name is denied even with an active profile and a fallback DSN.
	cfg.AddConnection(cfg.Connections[1])
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	if got := call(t, s, "tables", args{"connection": "sales"}, true); got != errDenied.Error() {
		t.Fatal(got)
	}
	cfg.RemoveConnection(len(cfg.Connections) - 1)
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	if got := call(t, s, "tables", args{"connection": "sales"}, false); !strings.Contains(got, "hidden") {
		t.Fatal(got)
	}
	const statement = "SELECT source FROM orders ORDER BY id"
	if got := call(t, s, "query", args{"connection": "sales", "sql": statement}, false); got != `{"columns":["source"],"row_count":2,"rows":[["B"],["B"]],"truncated":true}` {
		t.Fatal(got)
	}
	checkToolError(t, s, "query", args{"connection": "sales", "sql": statement, "limit": 3}, "invalid_input", "correct_input")
	checkToolError(t, s, "query", args{"connection": "sales", "sql": "SELECT hex(zeroblob(300))"}, "invalid_input", "correct_input")
	if got := call(t, s, "list_connections", args{}, false); got != public {
		t.Fatal(got)
	}
}

func TestDiscoveryExpiredAndEmpty(t *testing.T) {
	isolatedDiscovery(t)
	for _, tools := range []string{"tools=[]", "tools=['ping']\nexpires_at='2000-01-01T00:00:00Z'"} {
		body := fmt.Sprintf("[[connections]]\nname='old'\nprofile='private_value'\nmode='catalog'\n%s", tools)
		s, _ := discoverySession(t, t.Context(), body)
		assertTools(t, s, "list_connections")
		if got := call(t, s, "list_connections", args{}, false); got != `{"connections":[]}` {
			t.Fatal(got)
		}
		checkToolError(t, s, "ping", args{"connection": "old"}, "permission_denied", "check_permissions")
	}
}
