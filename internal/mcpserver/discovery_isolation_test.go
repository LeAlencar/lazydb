package mcpserver

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/lealencar/lazydb/internal/audit"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/export"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const pairedQueries = `[[connections]]
name = "east"
profile = "private_value_A"
mode = "database-role"
tools = ["ping", "query"]
limits.max_rows = 1
%s
[[connections]]
name = "west"
profile = "private_value_B"
mode = "database-role"
tools = ["query"]
limits.max_rows = 2
`

func TestDiscoveryPagingAndAudit(t *testing.T) {
	isolatedDiscovery(t)
	discoveryDatabases(t)
	dir := filepath.Join(t.TempDir(), "audit")
	t.Setenv(audit.Environment, dir)
	op := audit.StartCLI(io.Discard, "mcp")
	body := fmt.Sprintf(pairedQueries, "")
	s, _ := discoverySession(t, op.Context(t.Context()), body)
	call(t, s, "list_connections", args{}, false)
	const sql = "SELECT id, source FROM orders ORDER BY id"
	var first queryResult
	data := call(t, s, "query", args{"connection": "east", "sql": sql, "page": true}, false)
	if json.Unmarshal([]byte(data), &first) != nil || first.NextPageToken == "" || !strings.Contains(data, `[["1","A"]]`) {
		t.Fatal(data)
	}
	cont := args{"connection": "west", "sql": sql, "page_token": first.NextPageToken}
	call(t, s, "query", cont, true)
	if got := call(t, s, "query", args{"connection": "west", "sql": sql}, false); !strings.Contains(got, `[["1","B"],["2","B"]]`) {
		t.Fatal(got)
	}
	cont["connection"] = "east"
	if got := call(t, s, "query", cont, false); !strings.Contains(got, `[["2","A"]]`) {
		t.Fatal(got)
	}
	other, _ := discoverySession(t, t.Context(), body)
	call(t, other, "query", cont, true)
	call(t, s, "ping", args{"connection": "west"}, true)
	call(t, s, "ping", args{"connection": "private_value_ungranted"}, true)

	raw, err := os.ReadFile(filepath.Join(dir, "audit.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{"east", "west", "private_value", "SELECT", "orders", first.NextPageToken} {
		if bytes.Contains(raw, []byte(private)) {
			t.Fatal("audit included private input")
		}
	}
	profile := func(suffix string) string {
		sum := sha256.Sum256([]byte("private_value_" + suffix))
		return fmt.Sprintf("profile:%x", sum[:16])
	}
	a, b := profile("A"), profile("B")
	type event struct {
		Action, Profile, Status string
		Count                   int
		Truncated               bool
	}
	want := []event{
		{"list_connections", "none", "ok", 2, false},
		{"query", a, "ok", 1, true}, {"query", b, "error", 0, false}, {"query", b, "ok", 2, true},
		{"query", a, "ok", 1, true}, {"ping", b, "error", 0, false}, {"ping", "none", "error", 0, false},
	}
	lines := bytes.Split(bytes.TrimSpace(raw), []byte("\n"))
	if len(lines) != len(want) {
		t.Fatalf("got %d audit events", len(lines))
	}
	for i, line := range lines {
		var got event
		if json.Unmarshal(line, &got) != nil || got != want[i] {
			t.Errorf("unexpected event %s", line)
		}
	}
}

func TestDiscoveryConcurrentCancellation(t *testing.T) {
	for _, mode := range []string{"request", "expiry", "timeout", "shutdown"} {
		t.Run(mode, func(t *testing.T) {
			isolatedDiscovery(t)
			discoveryDatabases(t)
			synctest.Test(t, func(t *testing.T) {
				testDiscoveryInterrupt(t, mode)
			})
		})
	}
}

func testDiscoveryInterrupt(t *testing.T, mode string) {
	delay := time.Second
	var setting string
	switch mode {
	case "expiry":
		setting = fmt.Sprintf("expires_at=%q", time.Now().Add(delay).Format(time.RFC3339Nano))
	case "timeout":
		setting = "limits.timeout_ms=1000"
	}
	s, stop := discoverySession(t, t.Context(), fmt.Sprintf(pairedQueries, setting))
	started, release := make(chan struct{}), make(chan struct{})
	resume := sync.OnceFunc(func() { close(release) })
	defer resume()
	var steps int
	reportSteps.Store(t.Name(), func() error {
		steps++
		if steps == 1 {
			close(started)
			<-release
		}
		return nil
	})
	defer reportSteps.Delete(t.Name())
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var result *mcp.CallToolResult
	var err error
	done := make(chan struct{})
	go func() {
		defer close(done)
		result, err = s.CallTool(ctx, &mcp.CallToolParams{Name: "query", Arguments: args{
			"connection": "east", "sql": fmt.Sprintf("SELECT sum(lazydb_test_step('%s')) FROM orders", t.Name()),
		}})
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("first query did not start")
	}
	// A blocked SQLite operation must not hold a server-wide connection lock.
	west := func() {
		got := call(t, s, "query", args{"connection": "west", "sql": "SELECT source FROM orders"}, false)
		if !strings.Contains(got, `[["B"],["B"]]`) {
			t.Fatal(got)
		}
	}
	west()
	switch mode {
	case "request":
		cancel()
	case "shutdown":
		stop()
	default:
		time.Sleep(delay)
	}
	synctest.Wait()
	resume()
	synctest.Wait()
	<-done
	if steps != 1 {
		t.Fatalf("cancelled query processed %d rows", steps)
	}
	switch mode {
	case "shutdown":
		if result != nil || !errors.Is(err, mcp.ErrConnectionClosed) {
			t.Fatalf("shutdown: %v %v", result, err)
		}
		return
	case "request":
		if result != nil || !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled query: %v %v", result, err)
		}
	default:
		code := "timeout"
		if mode == "expiry" {
			code = "permission_denied"
		}
		if err != nil || !result.IsError || result.StructuredContent != nil || result.Meta["error"].(map[string]any)["code"] != code {
			t.Fatalf("unexpected denial: %v %v", result, err)
		}
	}
	west()
	if mode == "expiry" {
		assertTools(t, s, "list_connections", "query")
		if got := call(t, s, "list_connections", args{}, false); got != `{"connections":[{"name":"west","tools":["query"]}]}` {
			t.Fatal(got)
		}
		checkToolError(t, s, "query", args{"connection": "east", "sql": "SELECT 1"}, "permission_denied", "check_permissions")
	} else {
		if got := call(t, s, "query", args{"connection": "east", "sql": "SELECT source FROM orders"}, false); !strings.Contains(got, `[["A"]]`) {
			t.Fatal(got)
		}
	}
}

func discoveryReport(name, profile, dir string, rows int) string {
	return fmt.Sprintf(`[[connections]]
name = %q
profile = %q
mode = "reports-only"
tools = ["list_reports","describe_report","run_report"]
reports = ["orders"]
limits.max_rows = %d
[connections.output]
directory = %q
formats = ["csv"]
max_rows = 3
max_bytes = 4096
[[connections.output.masks]]
report = "orders"
columns = ["secret"]
`, name, profile, rows, dir)
}

func TestDiscoveryReports(t *testing.T) {
	src, a := reportFixtures(t, "SELECT source, secret, email FROM orders ORDER BY id")
	b := filepath.Join(t.TempDir(), "other")
	if err := os.Mkdir(b, 0700); err != nil {
		t.Fatal(err)
	}
	cfg := discoveryDatabases(t)
	if err := json.Unmarshal([]byte(`{"required_report_masks":{"orders":["email"]}}`), &cfg.Connections[0]); err != nil {
		t.Fatal(err)
	}
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	first := discoveryReport("east", "private_value_A", a, 1)
	// The same directory cannot be shared by two grants.
	d, err := LoadDiscovery(writePolicy(t, first+discoveryReport("west", "private_value_B", a, 2)))
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Serve(t.Context(), "test", time.Second, strings.NewReader(""), io.Discard); err != errPolicy {
		t.Fatalf("shared directory accepted: %v", err)
	}
	second := discoveryReport("west", "private_value_B", b, 2)
	s, _ := discoverySession(t, t.Context(), first+second)
	assertTools(t, s, "describe_report", "list_connections", "list_reports", "run_report")
	if err := os.WriteFile(filepath.Join(src, "orders.sql"), []byte("SELECT 'private_value' AS secret"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, dir string
		rows      [][]string
	}{
		{"east", a, [][]string{{"A", "[REDACTED]", "[REDACTED]"}}},
		{"west", b, [][]string{{"B", "[REDACTED]", "email1"}, {"B", "[REDACTED]", "email2"}}},
	} {
		call(t, s, "query", args{"connection": tc.name, "sql": "SELECT 1"}, true)
		call(t, s, "run_report", args{"connection": tc.name, "name": "private_value"}, true)
		if got := call(t, s, "list_reports", args{"connection": tc.name}, false); got != `{"reports":["orders"]}` {
			t.Fatal(got)
		}
		in := args{"connection": tc.name, "name": "orders"}
		call(t, s, "describe_report", in, false)
		got := call(t, s, "run_report", in, false)
		var receipt export.Summary
		if json.Unmarshal([]byte(got), &receipt) != nil || len(receipt.Files) != 1 || receipt.RowCount != len(tc.rows) || !receipt.Truncated || strings.Contains(got, "private_value") {
			t.Fatal(got)
		}
		data, err := os.ReadFile(filepath.Join(tc.dir, receipt.Files[0]))
		if err != nil {
			t.Fatal(err)
		}
		records, err := csv.NewReader(bytes.NewReader(data)).ReadAll()
		if err != nil || len(records) == 0 || !reflect.DeepEqual(records[1:], tc.rows) {
			t.Fatalf("unexpected report: %q %v", data, err)
		}
	}
}

func TestDiscoveryFirstUseCancelsExternalLookup(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX fake provider")
	}
	isolatedDiscovery(t)
	const ref = "op://work/acme/url"
	dir, err := filepath.Abs("../secretref/testdata")
	if err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(t.TempDir(), "calls")
	t.Setenv("PATH", dir)
	t.Setenv("LAZYDB_FAKE_LOG", log)
	t.Setenv("LAZYDB_FAKE_REF", ref)
	t.Setenv("LAZYDB_FAKE_MODE", "slow")
	cfg := &config.Config{Connections: []config.Connection{{Name: "acme", SecretRef: ref}}}
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	w := workspace{policy: &Policy{profile: "acme"}, gate: make(chan struct{}, 1)}
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	now := time.Now()
	_, err = w.open(ctx)
	if err == nil || w.target.pool != nil || ctx.Err() == nil || time.Since(now) > 3*time.Second {
		t.Fatal("first-use deadline ignored")
	}
	if got, err := os.ReadFile(log); err != nil || string(got) != "read "+ref+"\n" {
		t.Fatal("incorrect lookup count")
	}
	t.Setenv("LAZYDB_FAKE_MODE", "locked")
	t.Setenv("LAZYDB_FAKE_VALUE", "do_not_emit")
	if _, err := w.open(t.Context()); err == nil || w.target.pool != nil {
		t.Fatal("retry should also fail closed")
	}
	if got, _ := os.ReadFile(log); string(got) != "read "+ref+"\nread "+ref+"\n" {
		t.Fatal("cancelled call blocked retry")
	}
}
