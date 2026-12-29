package mcpserver

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/lealencar/lazydb/internal/catalog"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const cachedGrant = `profile="private_value_A"
mode="catalog"
tools=["context"]
catalog=[{schema="main",table="orders"}]
context_ttl_seconds=3600
`

func contextCacheSession(t *testing.T, path string) *mcp.ClientSession {
	t.Helper()
	d, err := LoadDiscovery(path)
	if err != nil {
		t.Fatal(err)
	}
	s, _ := connectStdio(t, t.Context(), func(ctx context.Context, in io.Reader, out io.Writer) error {
		return d.Serve(ctx, "test", 5*time.Second, in, out)
	})
	return s
}

func contextCacheID(t *testing.T, data string) string {
	t.Helper()
	var result struct {
		ID string `json:"snapshot_id"`
	}
	if json.Unmarshal([]byte(data), &result) != nil || result.ID == "" || strings.Contains(data, "private_value") {
		t.Fatal(data)
	}
	return result.ID
}

func TestContextCacheOptIn(t *testing.T) {
	isolatedDiscovery(t)
	discoveryDatabases(t)
	for _, bad := range []string{"0", "-1", "86401", "true", `"10"`} {
		if _, err := LoadPolicy(writePolicy(t, strings.Replace(cachedGrant, "3600", bad, 1))); err != errPolicy {
			t.Fatalf("accepted lifetime %s", bad)
		}
	}
	if _, err := LoadPolicy(writePolicy(t, strings.Replace(cachedGrant, `"context"`, `"tables"`, 1))); err != errPolicy {
		t.Fatal("enabled persistence without context")
	}
	const header = "[[connections]]\nname='shop'\n"
	session := contextCacheSession(t, writePolicy(t, header+strings.Split(cachedGrant, "context_ttl_seconds")[0]))
	call(t, session, "context", args{"connection": "shop", "snapshot": true}, false)
	optedIn := contextCacheSession(t, writePolicy(t, header+cachedGrant))
	call(t, optedIn, "context", args{"connection": "shop"}, false)
	for _, input := range []args{
		{"connection": "shop", "snapshot": true, "context_ttl_seconds": 60},
		{"connection": "shop", "snapshot": true, "path": "private_value"},
		{"connection": "shop", "since": "../../private_value"},
	} {
		checkToolError(t, optedIn, "context", input, "invalid_input", "correct_input")
	}
	path, _ := config.Path()
	for _, name := range []string{contextKey, "mcp-context"} {
		if _, err := os.Lstat(filepath.Join(filepath.Dir(path), name)); !os.IsNotExist(err) {
			t.Fatalf("created %s without a persistent save", name)
		}
	}
}

func TestContextCacheRestartAndScope(t *testing.T) {
	isolatedDiscovery(t)
	cfg := discoveryDatabases(t)
	const body = "[[connections]]\nname='shop'\n" + cachedGrant + "[[connections]]\nname='other'\n" +
		`profile="private_value_B"
mode="database-role"
tools=["context"]
context_ttl_seconds=3600
`
	path := writePolicy(t, body)
	var id string
	t.Run("save", func(t *testing.T) {
		s := contextCacheSession(t, path)
		raw := call(t, s, "context", args{"connection": "shop", "snapshot": true}, false)
		id = contextCacheID(t, raw)
		if !strings.Contains(raw, "orders") || strings.Contains(raw, "hidden") || strings.Contains(raw, "secret1") {
			t.Fatal(raw)
		}
	})
	conn, err := sql.Open("sqlite", cfg.Connections[0].Database)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.Exec("ALTER TABLE orders ADD COLUMN qty INT DEFAULT 1777"); err != nil {
		t.Fatal(err)
	}
	s := contextCacheSession(t, path)
	for _, input := range []args{
		{"connection": "other", "since": id}, {"connection": "shop", "since": id, "table": "orders"},
		{"connection": "shop", "since": id, "limit": 19}, {"connection": "shop", "since": id, "schema": "other"},
	} {
		if msg := call(t, s, "context", input, true); msg != catalog.ErrBaseline.Error() {
			t.Fatal(msg)
		}
	}
	since := args{"connection": "shop", "since": id}
	if msg := call(t, contextCacheSession(t, writePolicy(t, body)), "context", since, true); msg != catalog.ErrBaseline.Error() {
		t.Fatal("copied grant inherited a handle", msg)
	}
	raw := call(t, s, "context", since, false)
	var delta sessionDelta
	if json.Unmarshal([]byte(raw), &delta) != nil || delta.State != "changed" || len(delta.Changed) != 1 ||
		delta.Changed[0].Columns == nil || len(delta.Changed[0].Columns.Added) != 1 ||
		delta.Changed[0].Columns.Added[0].Name != "qty" || strings.Contains(raw, "1777") || strings.Contains(raw, "hidden") {
		t.Fatal(raw)
	}
	for _, changed := range []string{
		strings.Replace(body, "orders", "hidden", 1),
		strings.Replace(body, "3600", "1800", 1),
		strings.Replace(body, "tools=[\"context\"]", "tools=[\"context\",\"tables\"]", 1),
	} {
		if err := os.WriteFile(path, []byte(changed), 0600); err != nil {
			t.Fatal(err)
		}
		for _, client := range []*mcp.ClientSession{s, contextCacheSession(t, path)} {
			if msg := call(t, client, "context", since, true); msg != catalog.ErrBaseline.Error() {
				t.Fatal(msg)
			}
		}
	}
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	cfg.Connections[0].Database = cfg.Connections[1].Database
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	for _, client := range []*mcp.ClientSession{s, contextCacheSession(t, path)} {
		checkToolError(t, client, "context", since, "invalid_input", "correct_input")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	checkToolError(t, s, "context", args{"connection": "shop", "snapshot": true}, "invalid_input", "correct_input")
}

func TestContextCacheResolvedTarget(t *testing.T) {
	isolatedDiscovery(t)
	cfg := discoveryDatabases(t)
	first, second := cfg.Connections[0].DSN(), cfg.Connections[1].DSN()
	// Both files have the same basename. The profile and grant stay identical.
	cfg.Connections[0] = config.Connection{Name: "private_value_A", Env: "LAZYDB_DSN"}
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	path := writePolicy(t, "[[connections]]\nname='shop'\n"+cachedGrant)
	t.Setenv("LAZYDB_DSN", first)
	s := contextCacheSession(t, path)
	id := contextCacheID(t, call(t, s, "context", args{"connection": "shop", "snapshot": true}, false))
	t.Setenv("LAZYDB_DSN", second)
	checkToolError(t, contextCacheSession(t, path), "context", args{"connection": "shop", "since": id}, "invalid_input", "correct_input")
}

func cachedDemoPolicy(t *testing.T, path string, pool db.Backend) *Policy {
	t.Helper()
	p, err := LoadPolicy(path)
	if err != nil {
		t.Fatal(err)
	}
	c := config.Connection{Name: p.profile, Env: "LAZYDB_DSN"}
	if err := config.Save(&config.Config{Connections: []config.Connection{c}}); err != nil {
		t.Fatal(err)
	}
	p, err = p.WithContextTarget(pool, &c, c.DSN())
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestContextCacheConcurrentAdvance(t *testing.T) {
	isolatedDiscovery(t)
	path := writePolicy(t, cachedGrant)
	a, b := demo(t), demo(t)
	first := cachedDemoPolicy(t, path, a)
	second := cachedDemoPolicy(t, path, b)
	s1, _ := connectPolicy(t, a, 5*time.Second, first)
	s2, _ := connectPolicy(t, b, 5*time.Second, second)
	id := contextCacheID(t, call(t, s1, "context", args{"snapshot": true}, false))
	stale, err := first.cache.load(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	type response struct {
		result *mcp.CallToolResult
		err    error
	}
	done := make(chan response, 2)
	for _, session := range []*mcp.ClientSession{s1, s2} {
		go func() {
			result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "context", Arguments: args{"since": id, "snapshot": true}})
			done <- response{result, err}
		}()
	}
	var winner string
	for range 2 {
		r := <-done
		if r.err != nil || r.result == nil {
			t.Fatal(r.err)
		}
		msg := r.result.Content[0].(*mcp.TextContent).Text
		if r.result.IsError {
			if r.result.StructuredContent != nil || msg != catalog.ErrBaseline.Error() {
				t.Fatal(msg)
			}
		} else {
			if winner != "" || !strings.Contains(msg, `"state":"unchanged"`) {
				t.Fatal("two writers advanced the same handle", msg)
			}
			winner = contextCacheID(t, msg)
		}
	}
	if winner == "" || winner == id {
		t.Fatal("no new baseline")
	}
	// Also exercise the commit race if the second client lost at admission.
	if err := first.saveContext(t.Context(), stale, "stale", stale.Data); !errors.Is(err, catalog.ErrBaseline) {
		t.Fatal("expected a stale write to fail", err)
	}
	for _, session := range []*mcp.ClientSession{s1, s2} {
		checkToolError(t, session, "context", args{"since": id}, "invalid_input", "correct_input")
		call(t, session, "context", args{"since": winner}, false)
	}
}

func TestContextCacheIncompleteAndVisibility(t *testing.T) {
	isolatedDiscovery(t)
	all := strings.Replace(cachedGrant, `table="orders"}`, `table="orders"},{schema="main",table="customers"},{schema="main",table="pending_orders"}`, 1)
	b := &shrinkingCatalog{Backend: demo(t)}
	p := cachedDemoPolicy(t, writePolicy(t, all), b)
	s, _ := connectPolicy(t, b, 5*time.Second, p)
	b.hide.Store(true)
	id := contextCacheID(t, call(t, s, "context", args{"snapshot": true, "limit": 2}, false))
	b.hide.Store(false)
	for _, input := range []args{{"snapshot": true, "limit": 2}, {"snapshot": true, "limit": 2, "since": id}} {
		got := call(t, s, "context", input, false)
		if !strings.Contains(got, `"truncated":true`) || strings.Contains(got, "snapshot_id") ||
			input["since"] != nil && !strings.Contains(got, `"state":"incomplete"`) {
			t.Fatal(got)
		}
	}
	b.hide.Store(true)
	call(t, s, "context", args{"limit": 2, "since": id}, false)

	b.hide.Store(false)
	path := writePolicy(t, strings.Replace(cachedGrant, `table="orders"}`, `table="orders"},{schema="main",table="customers"}`, 1))
	p = cachedDemoPolicy(t, path, b)
	s, _ = connectPolicy(t, b, 5*time.Second, p)
	id = contextCacheID(t, call(t, s, "context", args{"snapshot": true, "table": "orders", "depth": 0}, false))
	b.hide.Store(true)
	if msg := call(t, s, "context", args{"since": id, "table": "orders", "depth": 0}, true); msg != catalog.ErrBaseline.Error() {
		t.Fatal(msg)
	}
}

func TestContextCacheRetentionAndReset(t *testing.T) {
	isolatedDiscovery(t)
	pool := demo(t)
	var oldest, newest *Policy
	for i := range maxCachedContexts + 1 {
		p := cachedDemoPolicy(t, writePolicy(t, cachedGrant), pool)
		if err := p.saveContext(t.Context(), nil, fmt.Sprint(i), []byte(`{"table":"private_value"}`)); err != nil {
			t.Fatal(err)
		}
		if oldest == nil {
			oldest = p
		}
		newest = p
	}
	if _, err := oldest.cache.load(t.Context(), "0"); err == nil {
		t.Fatal("oldest slot survived eviction")
	}
	id := fmt.Sprint(maxCachedContexts)
	if _, err := newest.cache.load(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	cfg, _ := config.Path()
	key := filepath.Join(filepath.Dir(cfg), contextKey)
	file := filepath.Join(filepath.Dir(cfg), "mcp-context", "snapshots.db")
	for _, path := range []string{key, file} {
		info, err := os.Stat(path)
		if err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
			t.Fatal("expected private cache file", err)
		}
		data, err := os.ReadFile(path)
		if err != nil || bytes.Contains(data, []byte("private_value")) || bytes.Contains(data, []byte("LAZYDB_DSN")) {
			t.Fatal("unprotected cache", err)
		}
	}
	if err := os.Remove(key); err != nil {
		t.Fatal(err)
	}
	if _, err := newest.cache.load(t.Context(), id); err == nil {
		t.Fatal("accepted invalidated baseline")
	}
	if _, err := os.Stat(key); !os.IsNotExist(err) {
		t.Fatal("recreated missing key on read")
	}
}

func TestContextCacheExpiryAndIntegrity(t *testing.T) {
	isolatedDiscovery(t)
	pool := demo(t)
	p := cachedDemoPolicy(t, writePolicy(t, strings.Replace(cachedGrant, "3600", "1", 1)), pool)
	s, _ := connectPolicy(t, pool, 5*time.Second, p)
	id := contextCacheID(t, call(t, s, "context", args{"snapshot": true}, false))
	record, err := p.cache.load(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Until(time.Unix(0, record.Expires)))
	checkToolError(t, s, "context", args{"since": id, "snapshot": true}, "invalid_input", "correct_input")
	store, err := openContextCache(true)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if _, err := store.Exec("UPDATE snapshots SET expires=?", time.Now().Add(time.Hour).UnixNano()); err != nil {
		t.Fatal(err)
	}
	checkToolError(t, s, "context", args{"since": id}, "invalid_input", "correct_input")
	id = contextCacheID(t, call(t, s, "context", args{"snapshot": true}, false))
	if _, err := store.Exec("UPDATE snapshots SET data=zeroblob(length(data))"); err != nil {
		t.Fatal(err)
	}
	checkToolError(t, s, "context", args{"since": id}, "invalid_input", "correct_input")
}

type contextCacheHook struct {
	db.Backend
	after func()
}

func (b contextCacheHook) DescribeTable(ctx context.Context, schema, table string) ([]db.ColumnInfo, error) {
	columns, err := b.Backend.DescribeTable(ctx, schema, table)
	b.after()
	return columns, err
}

func TestContextCacheRevokedDuringRefresh(t *testing.T) {
	isolatedDiscovery(t)
	pool := demo(t)
	path := writePolicy(t, cachedGrant)
	p := cachedDemoPolicy(t, path, pool)
	first, _ := connectPolicy(t, pool, 5*time.Second, p)
	id := contextCacheID(t, call(t, first, "context", args{"snapshot": true}, false))
	hook := contextCacheHook{pool, func() {
		if err := os.Remove(path); err != nil {
			t.Error(err)
		}
	}}
	second, _ := connectPolicy(t, hook, 5*time.Second, p)
	checkToolError(t, second, "context", args{"since": id, "snapshot": true}, "invalid_input", "correct_input")
	if _, err := p.cache.load(t.Context(), id); err != nil {
		t.Fatal("failed refresh replaced the baseline")
	}
}

func TestContextCacheRejectsUnsafeStore(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix permissions and symlinks")
	}
	isolatedDiscovery(t)
	pool := demo(t)
	p := cachedDemoPolicy(t, writePolicy(t, cachedGrant), pool)
	s, _ := connectPolicy(t, pool, 5*time.Second, p)
	cfg, _ := config.Path()
	dir := filepath.Join(filepath.Dir(cfg), "mcp-context")
	other := t.TempDir()
	if err := os.Symlink(other, dir); err != nil {
		t.Fatal(err)
	}
	if msg := call(t, s, "context", args{"snapshot": true}, true); msg != errContextCache.Error() {
		t.Fatal(msg)
	}
	if files, err := os.ReadDir(other); err != nil || len(files) != 0 {
		t.Fatal("followed a redirected cache directory", err)
	}
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	id := contextCacheID(t, call(t, s, "context", args{"snapshot": true}, false))
	if err := os.Chmod(filepath.Join(dir, "snapshots.db"), 0644); err != nil {
		t.Fatal(err)
	}
	checkToolError(t, s, "context", args{"since": id}, "invalid_input", "correct_input")
}
