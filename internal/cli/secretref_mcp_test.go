package cli

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func secretPolicy(t *testing.T, limits string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "policy.toml")
	if err := os.WriteFile(path, []byte("profile='reader'\nmode='catalog'\ntools=['ping']\n"+limits), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestSecretRefMCPPolicyDeadline(t *testing.T) {
	fakeOP(t)
	run(t, "", 0, "connections", "add", "reader", "--secret-ref", testSecretRef)
	t.Setenv("LAZYDB_FAKE_MODE", "slow")
	start := time.Now()
	_, msg := run(t, "", 1, "mcp", "--policy", secretPolicy(t, "[limits]\ntimeout_ms=100"))
	if time.Since(start) > 3*time.Second || !strings.Contains(msg, `"code":"timeout"`) || strings.Contains(msg, "do_not_emit") {
		t.Fatal("MCP policy timeout or redaction failed")
	}
}

// The only live target is the opt-in isolated PostgreSQL fixture. The provider
// always comes from the fake-only PATH, including during MCP initialization.
func TestSecretRefPostgres(t *testing.T) {
	checkProviderPostgres(t, testSecretRef, "read "+testSecretRef)
}

func checkProviderPostgres(t *testing.T, ref, call string) {
	t.Helper()
	dsn := os.Getenv("LAZYDB_TEST_DSN")
	if dsn == "" {
		t.Skip("set LAZYDB_TEST_DSN to run PostgreSQL tests")
	}
	log := fakeSecretProvider(t, ref)
	t.Setenv("LAZYDB_FAKE_VALUE", dsn)
	run(t, "", 0, "connections", "add", "reader", "--secret-ref", ref, "--production")
	checkSavedPostgres(t, log, call+"\n", call+"\n", dsn)
}

func checkSavedPostgres(t *testing.T, log, success, denied, secret string) {
	t.Helper()
	run(t, "", 0, "connections", "add", "other", "--secret-ref", "op://other/unused/url")
	checkPing(t, "postgres", "--conn", "reader")
	out, _ := run(t, "SELECT 42", 0, "query", "--conn", "reader")
	if !strings.Contains(out, `"rows":[["42"]]`) {
		t.Fatal("query did not use the selected target")
	}
	runDoctor(t, "", "--ping", "--conn", "reader")
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	watch := options{watchProfile: &cfg.Connections[0], limit: 1}.watchSource("SELECT 1 AS id", nil)
	defer watch.close()
	for range 2 {
		if _, err := watch.read(t.Context()); err != nil {
			t.Fatal("watch failed to read from the selected profile")
		}
	}
	watch.close()
	t.Setenv("LAZYDB_FAKE_MODE", "denied")
	if _, err := watch.read(t.Context()); err == nil || watch.pool != nil {
		t.Fatal("watch retained a stale value on reopen")
	}
	t.Setenv("LAZYDB_FAKE_MODE", "")
	policy := secretPolicy(t, "")
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	stdin, send := io.Pipe()
	recv, stdout := io.Pipe()
	var stderr bytes.Buffer
	done := make(chan int, 1)
	go func() {
		code := Run(ctx, "test", []string{"mcp", "--policy", policy}, stdin, stdout, &stderr)
		stdout.Close()
		done <- code
	}()
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	session, err := client.Connect(ctx, &mcp.IOTransport{Reader: recv, Writer: send}, nil)
	if err != nil {
		t.Fatal("MCP startup failed")
	}
	defer session.Close()
	list, err := session.ListTools(ctx, nil)
	if err != nil || len(list.Tools) != 1 || list.Tools[0].Name != "ping" {
		t.Fatal("unexpected tools")
	}
	for range 2 {
		result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "ping", Arguments: map[string]any{}})
		if err != nil || result.IsError || len(result.Content) != 1 {
			t.Fatal("MCP ping failed")
		}
		text := result.Content[0].(*mcp.TextContent).Text
		if !strings.Contains(text, "postgres") || strings.Contains(text, secret) || strings.Contains(text, "do_not_emit") {
			t.Fatal("unexpected MCP target or unredacted value")
		}
	}
	send.Close()
	select {
	case code := <-done:
		if code != 0 || stderr.Len() != 0 {
			t.Fatal("unexpected MCP stderr or exit")
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	calls, err := os.ReadFile(log)
	if err != nil || string(calls) != strings.Repeat(success, 4)+denied+success || strings.Contains(readProfileConfig(t), secret) {
		t.Fatal("unexpected provider reads or persisted value")
	}
}
