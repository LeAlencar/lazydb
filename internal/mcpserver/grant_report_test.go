package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func saveReportProfile(t *testing.T, raw string) {
	t.Helper()
	var c config.Connection
	if err := json.Unmarshal([]byte(raw), &c); err != nil {
		t.Fatal(err)
	}
	if err := config.Save(&config.Config{Connections: []config.Connection{c}}); err != nil {
		t.Fatal(err)
	}
}

const reportProfile = `{"name":"reader","env":"REPORT_GRANT_DEMO","required_report_masks":{"orders":["customer_id"]}}`

func reportGrant(t *testing.T, dir string, budget int64, formats ...string) Grant {
	t.Helper()
	saveReportProfile(t, reportProfile)
	g, err := CreateReportGrant(GrantScope{
		Profile: "reader", Task: "review", TimeoutMS: 5000, MaxRows: 2, MaxBytes: budget,
	}, 3*time.Second, ReportGrantOptions{Name: "orders", Directory: dir, Formats: formats, Columns: []string{"secret"}})
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func reportSession(t *testing.T, g Grant) *mcp.ClientSession {
	t.Helper()
	p, err := LoadGrant(t.Context(), g.ID)
	if err != nil {
		t.Fatal(err)
	}
	s, _ := connectPolicy(t, demo(t), time.Minute, p)
	assertTools(t, s, "run_report")
	return s
}

func TestReportGrantDenials(t *testing.T) {
	_, dir := reportFixtures(t, "SELECT customer_id, {{label:text}} AS secret FROM orders WHERE id >= {{n:int}}")
	g := reportGrant(t, dir, 65536, "csv")
	s := reportSession(t, g)
	for _, name := range []string{"ping", "query", "tables", "list_reports", "describe_report", "list_connections", "grants", "revoke", "propose_export"} {
		deniedTool(t, s, name)
	}
	params := []string{"label=private_value", "n=101"}
	deny := func(in args) {
		t.Helper()
		checkToolError(t, s, "run_report", in, "invalid_input", "correct_input")
	}
	for _, key := range []string{
		"profile", "conn", "connection", "dsn", "sql", "grant", "task", "ttl", "output_dir",
		"directory", "path", "filename", "csv", "format", "mask", "limit", "max_bytes", "timeout",
	} {
		deny(args{"name": "orders", "params": params, key: "private_value"})
	}
	for _, name := range []string{"Orders", "../orders", "orders.sql", "private_value", ""} {
		deny(args{"name": name, "params": params})
	}
	for _, values := range []any{
		[]string{"label=private_value"}, []string{"n=private_value", "label=x"},
		[]string{"n=1", "n=2", "label=private_value"}, []string{"n=1", "label=x", "sql=private_value"},
		args{"n": 1, "label": "private_value"},
	} {
		deny(args{"name": "orders", "params": values})
	}
	assertEmpty(t, dir)
}

func TestReportGrantChanges(t *testing.T) {
	const sql = "SELECT {{a:int}}, {{b:int}}, {{a:int}} AS secret, customer_id FROM orders"
	for _, change := range []string{"template", "missing", "directory", "production", "target", "remove masks", "add masks", "change limit", "change format", "change mask"} {
		t.Run(change, func(t *testing.T) {
			src, dir := reportFixtures(t, sql)
			g := reportGrant(t, dir, 65536, "csv")
			s := reportSession(t, g)
			path := filepath.Join(src, "orders.sql")
			switch change {
			case "template":
				// Same driver SQL, parameter list and file size, different repeated binding.
				if err := os.WriteFile(path, []byte(strings.Replace(sql, "{{a:int}} AS", "{{b:int}} AS", 1)), 0600); err != nil {
					t.Fatal(err)
				}
			case "missing":
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			case "directory":
				if err := os.Rename(dir, dir+".old"); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(dir, 0700); err != nil {
					t.Fatal(err)
				}
			case "production":
				saveReportProfile(t, strings.Replace(reportProfile, "{", `{"production":true,`, 1))
			case "target":
				saveReportProfile(t, strings.Replace(reportProfile, "REPORT_GRANT_DEMO", "PRIVATE_TARGET", 1))
			case "remove masks":
				saveReportProfile(t, `{"name":"reader","env":"REPORT_GRANT_DEMO"}`)
			case "add masks":
				saveReportProfile(t, strings.Replace(reportProfile, `"customer_id"`, `"customer_id","secret"`, 1))
			default:
				path := grantPath(t, g.ID)
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				edit := map[string][2]string{
					"change limit":  {`"max_rows":2`, `"max_rows":3`},
					"change format": {`"csv"`, `"html"`},
					"change mask":   {`"secret"`, `"customer_id"`},
				}[change]
				if err := os.WriteFile(path, []byte(strings.Replace(string(data), edit[0], edit[1], 1)), 0600); err != nil {
					t.Fatal(err)
				}
			}
			in := args{"name": "orders", "params": []string{"a=1", "b=2"}}
			checkToolError(t, s, "run_report", in, "permission_denied", "check_permissions")
			assertTools(t, s)
			assertGrantDenied(t, g.ID)
			assertEmpty(t, dir)
			if change == "directory" {
				assertEmpty(t, dir+".old")
			}
			if !strings.HasPrefix(change, "change ") {
				if _, err := RevokeGrant(g.ID); err != nil {
					t.Fatal("stale grant could not be revoked")
				}
			}
		})
	}
}

func TestReportGrantFailures(t *testing.T) {
	for _, tc := range []struct {
		name, sql string
		budget    int64
	}{
		{"missing profile mask", "SELECT 1 AS secret WHERE 0", 65536},
		{"missing grant mask", "SELECT 1 AS customer_id WHERE 0", 65536},
		{"driver", "SELECT private_value AS secret, 1 AS customer_id", 65536},
		{"file budget", "SELECT 1 AS secret, 1 AS customer_id", 1},
		{"receipt budget", "SELECT 1 AS secret, 1 AS customer_id", 100},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, dir := reportFixtures(t, tc.sql)
			g := reportGrant(t, dir, tc.budget, "csv")
			s := reportSession(t, g)
			call(t, s, "run_report", args{"name": "orders"}, true)
			assertEmpty(t, dir)
		})
	}
}

func TestReportGrantInterrupted(t *testing.T) {
	for _, mode := range []string{"expired", "revoked", "cancelled"} {
		t.Run(mode, func(t *testing.T) {
			_, dir := reportFixtures(t, "SELECT sum(lazydb_test_step({{key:text}})) AS secret, max(customer_id) AS customer_id FROM orders")
			previous := filepath.Join(dir, "existing.csv")
			if err := os.WriteFile(previous, []byte("unchanged"), 0600); err != nil {
				t.Fatal(err)
			}
			synctest.Test(t, func(t *testing.T) {
				g := reportGrant(t, dir, 1048576, "csv", "html", "xlsx")
				s := reportSession(t, g)
				started, release := make(chan struct{}), make(chan struct{})
				resume := sync.OnceFunc(func() { close(release) })
				defer resume()
				steps := 0
				reportSteps.Store(t.Name(), func() error {
					steps++
					if steps == 1 {
						close(started)
						<-release
					}
					return nil
				})
				defer reportSteps.Delete(t.Name())
				in := args{"name": "orders", "params": []string{"key=" + t.Name()}}
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				var r *mcp.CallToolResult
				var err error
				done := make(chan struct{})
				go func() {
					defer close(done)
					r, err = s.CallTool(ctx, &mcp.CallToolParams{Name: "run_report", Arguments: in})
				}()
				select {
				case <-started:
				case <-time.After(time.Second):
					t.Fatal("report never reached SQLite")
				}
				if got := call(t, s, "run_report", in, true); got != "another report is running" {
					t.Fatal("simultaneous request not rejected")
				}
				if files, err := os.ReadDir(dir); err != nil || len(files) != 4 {
					t.Fatal("expected three partial files and the existing file")
				}
				switch mode {
				case "expired":
					time.Sleep(time.Until(g.ExpiresAt))
				case "revoked":
					if _, err := RevokeGrant(g.ID); err != nil {
						t.Fatal(err)
					}
					time.Sleep(grantPoll)
				case "cancelled":
					cancel()
				}
				synctest.Wait()
				resume()
				synctest.Wait()
				select {
				case <-done:
				default:
					t.Fatal("call did not return")
				}
				if steps != 1 {
					t.Fatal("export continued after interruption")
				}
				if files, err := os.ReadDir(dir); err != nil || len(files) != 1 {
					t.Fatal("partial files left behind")
				}
				if data, err := os.ReadFile(previous); err != nil || string(data) != "unchanged" {
					t.Fatal("existing file modified")
				}
				if mode == "cancelled" {
					if r != nil || !errors.Is(err, context.Canceled) {
						t.Fatal("cancelled request leaked a result")
					}
					assertTools(t, s, "run_report")
					return
				}
				if err != nil || r == nil || !r.IsError || r.StructuredContent != nil || r.Meta["error"].(map[string]any)["code"] != "permission_denied" {
					t.Fatal("late result escaped after loss of authorization")
				}
				assertTools(t, s)
				checkToolError(t, s, "run_report", in, "permission_denied", "check_permissions")
				assertGrantDenied(t, g.ID)
			})
		})
	}
}

// Finish the query before the first monitor poll. The middleware must still
// reject the receipt and discard the completed files on its final check.
func TestReportGrantRevokedBetweenPolls(t *testing.T) {
	_, dir := reportFixtures(t, "SELECT lazydb_test_step({{key:text}}) AS secret, 1 AS customer_id")
	synctest.Test(t, func(t *testing.T) {
		g := reportGrant(t, dir, 65536, "csv", "html")
		s := reportSession(t, g)
		reportSteps.Store(t.Name(), func() error {
			_, err := RevokeGrant(g.ID)
			return err
		})
		defer reportSteps.Delete(t.Name())
		in := args{"name": "orders", "params": []string{"key=" + t.Name()}}
		checkToolError(t, s, "run_report", in, "permission_denied", "check_permissions")
		if !time.Now().Equal(g.CreatedAt) {
			t.Fatal("unexpected reliance on polling")
		}
		assertEmpty(t, dir)
	})
}
