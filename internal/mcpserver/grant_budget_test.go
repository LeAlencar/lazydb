package mcpserver

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/export"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func budgetGrant(t *testing.T, caps GrantBudget) Grant {
	t.Helper()
	if err := config.Save(&config.Config{Connections: []config.Connection{{Name: "reader", Env: "LAZYDB_GRANT_FIXTURE"}}}); err != nil {
		t.Fatal(err)
	}
	g, err := CreateGrant(GrantScope{
		Profile: "reader", Task: "ticket", Tools: GrantTools(), MaxBytes: 4096, MaxRows: 2,
		TimeoutMS: 5000, Budget: &caps,
	}, 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func budgetRemaining(t *testing.T, g Grant) *GrantRemaining {
	t.Helper()
	grants, err := ListGrants()
	if err != nil {
		t.Fatal(err)
	}
	for _, grant := range grants {
		if grant.ID == g.ID && grant.Remaining != nil {
			return grant.Remaining
		}
	}
	t.Fatal("missing balance")
	return nil
}

func budgetDenial(t *testing.T, s *mcp.ClientSession, name string, in args, reason string) {
	t.Helper()
	r, err := s.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: in})
	if err != nil {
		t.Fatal(err)
	}
	meta, _ := r.Meta["error"].(map[string]any)
	data, _ := json.Marshal(r)
	if !r.IsError || r.StructuredContent != nil || meta["code"] != "permission_denied" ||
		meta["reason"] != reason || strings.Contains(string(data), "private_value") {
		t.Fatalf("expected %s, got %v", reason, r.Meta)
	}
}

func TestGrantBudgetQueryAndCatalog(t *testing.T) {
	isolatedDiscovery(t)
	g := budgetGrant(t, GrantBudget{Calls: 6, Rows: 5})
	s, _ := connectPolicy(t, demo(t), time.Second, grantPolicy(t, g))
	checkToolError(t, s, "query", args{"sql": "SELECT 1", "limit": 3}, "invalid_input", "correct_input")
	checkToolError(t, s, "query", args{"sql": "private_value"}, "invalid_input", "correct_input")
	// A backend failure also costs a call but no rows.
	call(t, s, "query", args{"sql": "SELECT * FROM private_value"}, true)
	call(t, s, "schemas", args{}, false)
	call(t, s, "context", args{"limit": 1}, false)
	if left := budgetRemaining(t, g); *left.Calls != 2 || *left.Rows != 3 || left.Bytes != nil {
		t.Fatalf("wrong balance: %+v", left)
	}
	const sql = "SELECT id FROM orders ORDER BY id"
	var first, last queryResult
	raw := call(t, s, "query", args{"sql": sql, "page": true}, false)
	if json.Unmarshal([]byte(raw), &first) != nil || first.RowCount != 2 || first.NextPageToken == "" {
		t.Fatal("missing first page")
	}
	raw = call(t, s, "query", args{"sql": sql, "page_token": first.NextPageToken}, false)
	if json.Unmarshal([]byte(raw), &last) != nil || last.RowCount != 1 || !last.Truncated {
		t.Fatal("last page did not shrink to the available row")
	}
	if left := budgetRemaining(t, g); *left.Calls != 0 || *left.Rows != 0 {
		t.Fatal("page charges did not persist")
	}
	restarted, _ := connectPolicy(t, demo(t), time.Second, grantPolicy(t, g))
	budgetDenial(t, restarted, "ping", args{}, "calls_exhausted")
}

func TestGrantBudgetBytes(t *testing.T) {
	isolatedDiscovery(t)
	const exact = `{"columns":["x"],"row_count":1,"rows":[["São"]],"truncated":false}`
	g := budgetGrant(t, GrantBudget{Calls: 5, Bytes: int64(2 * len(exact)), Rows: 3})
	s, _ := connectPolicy(t, demo(t), time.Second, grantPolicy(t, g))
	in := args{"sql": "SELECT 'São' AS x"}
	if call(t, s, "query", in, false) != exact {
		t.Fatal("unexpected JSON")
	}
	budgetDenial(t, s, "query", args{"sql": "SELECT 'São!' AS x"}, "bytes_exhausted")
	if left := budgetRemaining(t, g); *left.Bytes != int64(len(exact)) || *left.Calls != 3 || *left.Rows != 2 {
		t.Fatal("failed result consumed output allowance")
	}
	call(t, s, "query", in, false)
	budgetDenial(t, s, "ping", args{}, "bytes_exhausted")
	if left := budgetRemaining(t, g); *left.Bytes != 0 || *left.Calls != 2 || *left.Rows != 1 {
		t.Fatal("incorrect exact byte charge")
	}
}

func TestGrantBudgetInFlight(t *testing.T) {
	for _, mode := range []string{"cancel", "expire", "revoke"} {
		t.Run(mode, func(t *testing.T) {
			isolatedDiscovery(t)
			synctest.Test(t, func(t *testing.T) {
				g := budgetGrant(t, GrantBudget{Calls: 3, Rows: 1, Bytes: 8192})
				b := slowQuery{calls: make(chan context.Context, 2)}
				s, _ := connectPolicy(t, b, time.Minute, grantPolicy(t, g))
				other, _ := connectPolicy(t, b, time.Minute, grantPolicy(t, g))
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				in := args{"sql": "SELECT 'private_value'"}
				done := make(chan *mcp.CallToolResult, 1)
				go func() {
					r, _ := s.CallTool(ctx, &mcp.CallToolParams{Name: "query", Arguments: in})
					done <- r
				}()
				synctest.Wait()
				if len(b.calls) != 1 {
					t.Fatal("call never started")
				}
				if left := budgetRemaining(t, g); *left.Rows != 0 || *left.Bytes != 4096 || *left.Calls != 2 {
					t.Fatal("live reservation was not visible")
				}
				budgetDenial(t, other, "query", in, "rows_exhausted")
				switch mode {
				case "cancel":
					cancel()
				case "expire":
					time.Sleep(time.Until(g.ExpiresAt))
				case "revoke":
					if _, err := RevokeGrant(g.ID); err != nil {
						t.Fatal(err)
					}
					time.Sleep(grantPoll)
				}
				synctest.Wait()
				if len(done) != 1 || len(b.calls) != 1 || (<-b.calls).Err() == nil {
					t.Fatal("cancellation failed or depleted call reached backend")
				}
				if result := <-done; result != nil && (!result.IsError || result.StructuredContent != nil) {
					t.Fatal("late success")
				}
				left := budgetRemaining(t, g)
				if *left.Rows != 1 || *left.Bytes != 8192 || *left.Calls != 2 {
					t.Fatal("failed call should only consume a call")
				}
				if mode == "expire" {
					if left.TimeMS != 0 {
						t.Fatal("expiry reset")
					}
					budgetDenial(t, other, "query", in, "time_exhausted")
				}
			})
		})
	}
}

func TestGrantBudgetLostReservation(t *testing.T) {
	isolatedDiscovery(t)
	g := budgetGrant(t, GrantBudget{Calls: 2, Rows: 1, Bytes: 8192})
	p := grantPolicy(t, g)
	// End the first session without ever settling its durable reservation.
	r := grantReservation{account: p.grant.account}
	if err := r.reserve(t.Context(), p, &queryArgs{Limit: 2}); err != nil {
		t.Fatal(err)
	}
	p.grant.cancel()
	s, _ := connectPolicy(t, demo(t), time.Second, grantPolicy(t, g))
	budgetDenial(t, s, "tables", args{}, "rows_exhausted")
	call(t, s, "ping", args{}, false)
	if left := budgetRemaining(t, g); *left.Calls != 0 || *left.Rows != 0 || *left.Bytes >= 4096 {
		t.Fatal("restart restored an uncertain reservation")
	}
}

func TestGrantBudgetDamagedStore(t *testing.T) {
	isolatedDiscovery(t)
	g := budgetGrant(t, GrantBudget{Calls: 2})
	s, _ := connectPolicy(t, demo(t), time.Second, grantPolicy(t, g))
	path := filepath.Join(filepath.Dir(grantPath(t, g.ID)), g.account().name)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	other := budgetGrant(t, *g.Budget)
	for _, bad := range [][]byte{
		raw[:len(raw)/2], []byte(strings.Replace(string(raw), `"calls":2`, `"calls":1`, 1)),
		other.account().encode(*other.Budget), g.account().encode(GrantBudget{Calls: 3}),
	} {
		if err := os.WriteFile(path, bad, 0600); err != nil {
			t.Fatal(err)
		}
		assertGrantDenied(t, g.ID)
		budgetDenial(t, s, "ping", args{}, "accounting_unavailable")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	assertGrantDenied(t, g.ID)
	budgetDenial(t, s, "ping", args{}, "accounting_unavailable")
	if _, err := ListGrants(); err == nil {
		t.Fatal("reported an uncertain balance")
	}
	if revoked, err := RevokeGrant(g.ID); err != nil || revoked.Status != "revoked" || revoked.Remaining != nil {
		t.Fatal("unable to revoke damaged grant")
	}
}

func budgetReportGrant(t *testing.T, dir string, caps GrantBudget) Grant {
	t.Helper()
	saveReportProfile(t, reportProfile)
	g, err := CreateReportGrant(GrantScope{
		Profile: "reader", Task: "review", TimeoutMS: 5000, MaxRows: 2, MaxBytes: 65536, Budget: &caps,
	}, time.Minute, ReportGrantOptions{Name: "orders", Directory: dir, Formats: []string{"csv"}, Columns: []string{"secret"}})
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func TestGrantBudgetExport(t *testing.T) {
	_, dir := reportFixtures(t, "SELECT 'private_value' AS secret, customer_id FROM orders")
	in := args{"name": "orders"}
	// Measure receipt plus file at the same decimal width as the boundary.
	run := func(size int64) int64 {
		t.Helper()
		g := budgetReportGrant(t, dir, GrantBudget{Calls: 3, Rows: 1, Bytes: size, Exports: 1})
		s := reportSession(t, g)
		data := call(t, s, "run_report", in, false)
		var summary export.Summary
		if json.Unmarshal([]byte(data), &summary) != nil || summary.RowCount != 1 || !summary.Truncated ||
			len(summary.Files) != 1 || summary.Metadata == nil || summary.Metadata.Limit != 1 || summary.Metadata.MaxBytes != size {
			t.Fatal("wrong receipt")
		}
		path := filepath.Join(dir, summary.Files[0])
		contents, err := os.ReadFile(path)
		if err != nil || strings.Count(string(contents), "[REDACTED]") != 2 {
			t.Fatal("missing masked file")
		}
		total := int64(len(contents) + len(data))
		if left := budgetRemaining(t, g); *left.Exports != 0 || *left.Bytes != size-total || *left.Rows != 0 {
			t.Fatal("incorrect export charge")
		}
		budgetDenial(t, reportSession(t, g), "run_report", in, "exports_exhausted")
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		assertEmpty(t, dir)
		return total
	}
	total := run(999)
	if total < 101 || total > 999 || run(total) != total {
		t.Fatal("unexpected exact export boundary")
	}
	for _, size := range []int64{1, total - 1} {
		g := budgetReportGrant(t, dir, GrantBudget{Calls: 2, Rows: 1, Bytes: size, Exports: 1})
		budgetDenial(t, reportSession(t, g), "run_report", in, "bytes_exhausted")
		if left := budgetRemaining(t, g); *left.Calls != 1 || *left.Rows != 1 || *left.Bytes != size || *left.Exports != 1 {
			t.Fatal("failed export consumed output allowances")
		}
		assertEmpty(t, dir)
	}
}

func TestGrantBudgetLostAccountingDuringExport(t *testing.T) {
	for _, mode := range []string{"missing", "reservation lost"} {
		t.Run(mode, func(t *testing.T) {
			_, dir := reportFixtures(t, "SELECT lazydb_test_step({{key:text}}) AS secret, 1 AS customer_id")
			g := budgetReportGrant(t, dir, GrantBudget{Exports: 1})
			path := filepath.Join(filepath.Dir(grantPath(t, g.ID)), g.account().name)
			initial, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			reportSteps.Store(t.Name(), func() error {
				if mode == "missing" {
					return os.Remove(path)
				}
				return os.WriteFile(path, initial, 0600)
			})
			defer reportSteps.Delete(t.Name())
			budgetDenial(t, reportSession(t, g), "run_report", args{"name": "orders", "params": []string{"key=" + t.Name()}}, "accounting_unavailable")
			assertEmpty(t, dir)
		})
	}
}
