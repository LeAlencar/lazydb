package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/errcode"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func grantFixture(t *testing.T) Grant {
	t.Helper()
	if err := config.Save(&config.Config{Connections: []config.Connection{{Name: "reader", Env: "LAZYDB_GRANT_FIXTURE"}}}); err != nil {
		t.Fatal(err)
	}
	g, err := CreateGrant(GrantScope{
		Profile: "reader", Task: "ticket-17", Tools: []string{"query"}, TimeoutMS: 5000, MaxRows: 1, MaxBytes: 256,
	}, 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func grantPath(t *testing.T, id string) string {
	t.Helper()
	path, err := config.Path()
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(filepath.Dir(path), "grants", id+".json")
}

func grantPolicy(t *testing.T, g Grant) *Policy {
	t.Helper()
	p, err := LoadGrant(t.Context(), g.ID)
	if err != nil {
		t.Fatal(err)
	}
	p, err = p.WithProfile(config.Connection{Name: "reader", Env: "LAZYDB_GRANT_FIXTURE"})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func assertGrantDenied(t *testing.T, id string) {
	t.Helper()
	p, err := LoadGrant(t.Context(), id)
	if p != nil || errcode.Classify(err, errcode.Failed) != errcode.PermissionDenied || strings.Contains(err.Error(), "private_value") {
		t.Fatal("unexpected authorization or unsafe grant error")
	}
}

func TestTaskGrantLiveSessions(t *testing.T) {
	for _, mode := range []string{"revoked", "expired"} {
		t.Run(mode, func(t *testing.T) {
			isolatedDiscovery(t)
			synctest.Test(t, func(t *testing.T) {
				g := grantFixture(t)
				query, _ := connectPolicy(t, demo(t), time.Minute, grantPolicy(t, g))
				assertTools(t, query, "query")
				assertPageSchema(t, query, 1)
				deniedTool(t, query, "tables")
				deniedTool(t, query, "run_report")
				const sql = "SELECT id FROM orders ORDER BY id"
				checkToolError(t, query, "query", args{"sql": sql, "limit": 2}, "invalid_input", "correct_input")
				checkToolError(t, query, "query", args{"sql": "SELECT hex(zeroblob(256))"}, "invalid_input", "correct_input")
				var first queryResult
				raw := call(t, query, "query", args{"sql": sql, "page": true}, false)
				if json.Unmarshal([]byte(raw), &first) != nil || first.NextPageToken == "" || first.RowCount != 1 {
					t.Fatal("missing grant-scoped first page")
				}
				p := grantPolicy(t, g)
				// Simulate another process still opening its connection.
				setup, cancel := p.OperationContext(t.Context(), time.Minute)
				defer cancel()
				b := slowQuery{calls: make(chan context.Context, 2)}
				busy, _ := connectPolicy(t, b, time.Minute, p)
				type response struct {
					r   *mcp.CallToolResult
					err error
				}
				done := make(chan response, 2)
				var running []context.Context
				for range 2 {
					go func() {
						r, err := busy.CallTool(t.Context(), &mcp.CallToolParams{Name: "query", Arguments: args{"sql": "SELECT 'private_value'"}})
						done <- response{r, err}
					}()
					synctest.Wait()
					if len(b.calls) != 1 {
						t.Fatal("query never reached backend")
					}
					ctx := <-b.calls
					if deadline, ok := ctx.Deadline(); !ok || !deadline.Equal(g.ExpiresAt) {
						t.Fatal("grant did not bound ongoing work")
					}
					running = append(running, ctx)
				}
				if mode == "revoked" {
					if _, err := RevokeGrant(g.ID); err != nil {
						t.Fatal(err)
					}
					// No calls on the busy session to prompt cancellation.
					time.Sleep(grantPoll)
				} else {
					time.Sleep(time.Until(g.ExpiresAt))
				}
				synctest.Wait()
				if setup.Err() == nil || len(done) != 2 {
					t.Fatal("grant left setup or a call running")
				}
				for _, ctx := range running {
					res := <-done
					if ctx.Err() == nil || res.err != nil || !res.r.IsError || res.r.StructuredContent != nil ||
						res.r.Meta["error"].(map[string]any)["code"] != "permission_denied" ||
						strings.Contains(res.r.Content[0].(*mcp.TextContent).Text, "private_value") {
						t.Fatal("late success escaped the grant check")
					}
				}
				assertTools(t, busy)
				assertTools(t, query)
				checkToolError(t, query, "query", args{"sql": sql, "page_token": first.NextPageToken}, "permission_denied", "check_permissions")
				checkToolError(t, busy, "query", args{"sql": sql}, "permission_denied", "check_permissions")
				if len(b.calls) != 0 {
					t.Fatal("cached tool reached backend")
				}
				assertGrantDenied(t, g.ID)
				if list, err := ListGrants(); err != nil || len(list) != 1 || list[0].Status != mode {
					t.Fatal("wrong grant status")
				}
			})
		})
	}
}

func TestTaskGrantChecksBeforeReturningData(t *testing.T) {
	isolatedDiscovery(t)
	synctest.Test(t, func(t *testing.T) {
		g := grantFixture(t)
		s, _ := connectPolicy(t, demo(t), time.Minute, grantPolicy(t, g))
		// Query grants exclude run_report. Revoke query access during the
		// one-row lookahead, after SQLite returned the private row but
		// before the next monitor poll can cancel the call.
		calls := 0
		reportSteps.Store(t.Name(), func() error {
			calls++
			_, err := RevokeGrant(g.ID)
			return err
		})
		defer reportSteps.Delete(t.Name())
		in := args{"sql": "SELECT 'private_value' AS x UNION ALL SELECT lazydb_test_step('" + t.Name() + "')"}
		checkToolError(t, s, "query", in, "permission_denied", "check_permissions")
		checkToolError(t, s, "query", in, "permission_denied", "check_permissions")
		if calls != 1 || !time.Now().Equal(g.CreatedAt) {
			t.Fatal("revocation relied on polling or allowed another read")
		}
	})
}

func TestTaskGrantProfileChangesAndTimeout(t *testing.T) {
	isolatedDiscovery(t)
	synctest.Test(t, func(t *testing.T) {
		g := grantFixture(t)
		g.TimeoutMS = 300
		short, err := CreateGrant(g.GrantScope, time.Minute)
		if err != nil || short.ID == g.ID {
			t.Fatal("expected a separate task grant")
		}
		p := grantPolicy(t, short)
		b := slowQuery{calls: make(chan context.Context, 1)}
		s, _ := connectPolicy(t, b, time.Minute, p)
		if _, err := RevokeGrant(g.ID); err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		checkToolError(t, s, "query", args{"sql": "SELECT 1"}, "timeout", "review_timeout")
		if time.Since(start) != 300*time.Millisecond || (<-b.calls).Err() != context.DeadlineExceeded {
			t.Fatal("grant timeout was not enforced")
		}
		assertTools(t, s, "query")
		if err := config.Save(&config.Config{Connections: []config.Connection{
			{Name: g.Profile, Env: "LAZYDB_GRANT_FIXTURE", Production: true},
		}}); err != nil {
			t.Fatal(err)
		}
		assertTools(t, s)
		assertGrantDenied(t, short.ID)
		checkToolError(t, s, "query", args{"sql": "SELECT 1"}, "permission_denied", "check_permissions")
	})
}

func TestTaskGrantStore(t *testing.T) {
	isolatedDiscovery(t)
	g := grantFixture(t)
	path := grantPath(t, g.ID)
	dir := filepath.Dir(path)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	write := func(data []byte) {
		t.Helper()
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if runtime.GOOS != "windows" {
		for name, mode := range map[string]os.FileMode{dir: 0700, path: 0600} {
			if fi, err := os.Stat(name); err != nil || fi.Mode().Perm() != mode {
				t.Fatal("grant metadata is not private")
			}
			if err := os.Chmod(name, mode|0044); err != nil {
				t.Fatal(err)
			}
			assertGrantDenied(t, g.ID)
			if err := os.Chmod(name, mode); err != nil {
				t.Fatal(err)
			}
		}
	}
	p := grantPolicy(t, g)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	assertGrantDenied(t, g.ID)
	if !errors.Is(p.CheckExpiry(), errGrant) {
		t.Fatal("live session ignored missing record")
	}
	write(raw)
	if p.CheckExpiry() == nil {
		t.Fatal("restoring a record resurrected a closed session")
	}
	for _, data := range []string{
		"{}", "", "private_value", string(raw) + "{}", strings.Repeat("a", maxGrantSize+1),
		`{"password":"private_value",` + string(raw[1:]), `{"status":"revoked",` + string(raw[1:]),
		strings.Replace(string(raw), `"profile":`, `"PROFILE":`, 1),
		strings.Replace(string(raw), `"query"`, `"run_report"`, 1),
		strings.Replace(string(raw), `"max_rows":1`, `"max_rows":0`, 1),
		strings.Replace(string(raw), "ticket-17", "postgres://private_value", 1),
		strings.Replace(string(raw), g.ID, strings.Repeat("A", 26), 1),
		strings.Replace(string(raw), g.ExpiresAt.Format(time.RFC3339Nano), g.CreatedAt.Add(2*time.Hour).Format(time.RFC3339Nano), 1),
	} {
		write([]byte(data))
		assertGrantDenied(t, g.ID)
		if list, err := ListGrants(); err == nil || list != nil || strings.Contains(err.Error(), "private_value") {
			t.Fatal("listed malformed grant")
		}
	}
	write(raw)
	if runtime.GOOS != "windows" {
		if err := os.Rename(path, path+".orig"); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(path+".orig", path); err != nil {
			t.Fatal(err)
		}
		assertGrantDenied(t, g.ID)
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(path+".orig", path); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(dir, dir+".orig"); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(dir+".orig", dir); err != nil {
			t.Fatal(err)
		}
		assertGrantDenied(t, g.ID)
		if _, err := CreateGrant(g.GrantScope, time.Minute); err == nil {
			t.Fatal("created grant in a linked directory")
		}
	}
}
