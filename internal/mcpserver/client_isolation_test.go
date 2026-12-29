package mcpserver

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/export"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestClientIsolationScopedCatalog(t *testing.T) {
	isolatedDiscovery(t)
	cfg := discoveryDatabases(t)
	for i, client := range []string{"north", "south"} {
		c := cfg.Connections[i]
		cfg.Clients = append(cfg.Clients, config.Client{
			Name: client, Profiles: []string{c.Name}, Aliases: config.ClientAliases{"live": c.Name},
		})
		conn, err := sql.Open("sqlite", c.Database)
		if err != nil {
			t.Fatal(err)
		}
		_, err = conn.ExecContext(t.Context(), "ALTER TABLE orders ADD COLUMN "+client+"_only TEXT")
		if closeErr := conn.Close(); err != nil || closeErr != nil {
			t.Fatal(err, closeErr)
		}
	}
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	// The last grant names a working CLI alias, but there is no such saved profile.
	const policy = `[[connections]]
name="first"
profile="private_value_A"
mode="catalog"
tools=["context","describe"]
catalog=[{schema="main",table="orders"}]
[[connections]]
name="second"
profile="private_value_B"
mode="catalog"
tools=["context","describe"]
catalog=[{schema="main",table="orders"},{schema="main",table="hidden"}]
[[connections]]
name="offline"
profile="north/live"
mode="catalog"
tools=["describe"]
catalog=[{schema="main",table="orders"}]`
	s, _ := discoverySession(t, t.Context(), policy)
	const public = `{"connections":[{"name":"first","tools":["context","describe"]},{"name":"offline","tools":["describe"]},{"name":"second","tools":["context","describe"]}]}`
	if got := call(t, s, "list_connections", args{}, false); got != public {
		t.Fatal(got)
	}
	for _, name := range []string{"first", "second", "first"} {
		want, forbidden := "north_only", "south_only"
		if name == "second" {
			want, forbidden = forbidden, want
		}
		for _, tool := range []string{"describe", "context"} {
			got := call(t, s, tool, args{"connection": name, "table": "orders"}, false)
			if !strings.Contains(got, want) || strings.Contains(got, forbidden) ||
				strings.Contains(got, "hidden") != (name == "second") {
				t.Fatalf("%s %s returned the wrong catalog: %s", name, tool, got)
			}
		}
		checkToolError(t, s, "describe", args{"connection": "offline", "table": "orders"}, "permission_denied", "check_permissions")
	}
	call(t, s, "describe", args{"connection": "first", "table": "hidden"}, true)
	call(t, s, "describe", args{"connection": "second", "table": "hidden"}, false)
}

func TestClientIsolationConcurrentExports(t *testing.T) {
	t.Setenv("LAZYDB_DSN", db.DemoDSN)
	_, north := reportFixtures(t, `SELECT source, secret, email FROM orders
		WHERE CASE WHEN source = 'A' THEN lazydb_test_step({{key:text}}) ELSE 1 END ORDER BY id`)
	south := filepath.Join(t.TempDir(), "reports")
	if err := os.Mkdir(south, 0700); err != nil {
		t.Fatal(err)
	}
	cfg := discoveryDatabases(t)
	if err := json.Unmarshal([]byte(`{"required_report_masks":{"orders":["email"]}}`), &cfg.Connections[0]); err != nil {
		t.Fatal(err)
	}
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	policy := discoveryReport("north", "private_value_A", north, 1) + discoveryReport("south", "private_value_B", south, 1)
	synctest.Test(t, func(t *testing.T) {
		s, _ := discoverySession(t, t.Context(), policy)
		release := make(chan struct{})
		resume := sync.OnceFunc(func() { close(release) })
		defer resume()
		var steps int
		reportSteps.Store(t.Name(), func() error {
			steps++
			<-release
			return nil
		})
		defer reportSteps.Delete(t.Name())
		input := func(name string) args {
			return args{"connection": name, "name": "orders", "params": []string{"key=" + t.Name()}}
		}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		var result *mcp.CallToolResult
		var err error
		go func() {
			result, err = s.CallTool(ctx, &mcp.CallToolParams{Name: "run_report", Arguments: input("north")})
		}()
		synctest.Wait()
		if files, err := os.ReadDir(north); err != nil || len(files) != 1 || steps != 1 {
			t.Fatalf("North did not pause with an open export: %v %v", files, err)
		}
		// South must commit its own file while North still owns a partial file.
		completed := call(t, s, "run_report", input("south"), false)
		cancel()
		synctest.Wait()
		resume()
		synctest.Wait()
		if result != nil || !errors.Is(err, context.Canceled) || steps != 1 {
			t.Fatalf("North cancellation: %v %v, steps=%d", result, err, steps)
		}
		assertEmpty(t, north)
		retry := call(t, s, "run_report", input("north"), false)
		for _, tc := range []struct {
			dir, receipt string
			want         []string
		}{
			{north, retry, []string{"A", "[REDACTED]", "[REDACTED]"}},
			{south, completed, []string{"B", "[REDACTED]", "email1"}},
		} {
			var summary export.Summary
			files, err := os.ReadDir(tc.dir)
			if err != nil || len(files) != 1 || json.Unmarshal([]byte(tc.receipt), &summary) != nil ||
				!slices.Equal(summary.Files, []string{files[0].Name()}) || summary.RowCount != 1 || !summary.Truncated {
				t.Fatalf("wrong files after cancellation and retry: %v %v %s", files, err, tc.receipt)
			}
			raw, err := os.ReadFile(filepath.Join(tc.dir, files[0].Name()))
			if err != nil {
				t.Fatal(err)
			}
			rows, err := csv.NewReader(bytes.NewReader(raw)).ReadAll()
			if err != nil || len(rows) != 2 || !slices.Equal(rows[0], []string{"source", "secret", "email"}) || !slices.Equal(rows[1], tc.want) {
				t.Fatalf("unexpected report: %q %v", rows, err)
			}
		}
	})
}
