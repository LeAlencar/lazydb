package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/errcode"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const queryGrant = "profile='reader'\nmode='database-role'\ntools=['query']\n"

func TestInvalidExecutionLimits(t *testing.T) {
	for _, setting := range []string{
		"expires_at='private_value'", "expires_at=''", "expires_at=123",
		"expires_at='2099-01-01T00:00:00'", "expires_at=2099-01-01T00:00:00",
		"expires_at='2099-01-01T00:00:00+03:60'", "expires_at='2099-02-29T00:00:00Z'",
		"limits.max_rows=0", "limits.max_rows=1000001", "limits.max_rows=1.5",
		"limits.max_bytes=0", "limits.max_bytes=268435457", "limits.max_bytes='42'",
		"limits.timeout_ms=0", "limits.timeout_ms=-1", "limits.timeout_ms=9223372036855",
		"limits.timeout='1s'", "limits.MAX_ROWS=1", "limits.max_bytes=12\nlimits.max_bytes=24",
	} {
		if p, err := LoadPolicy(writePolicy(t, queryGrant+setting)); p != nil || err != errPolicy {
			t.Fatalf("unsafe validation for %s: %v", setting, err)
		}
	}
}

// Return a successful row even after cancellation to exercise the final check.
type slowQuery struct {
	db.Backend
	calls chan context.Context
}

func (b slowQuery) ReadQuery(ctx context.Context, _ string, _ int) (*db.QueryResult, error) {
	b.calls <- ctx
	<-ctx.Done()
	return &db.QueryResult{Columns: []string{"x"}, Rows: [][]string{{"private_value"}}}, nil
}

func TestPolicyExpiry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		expiry := time.Now().Add(3 * time.Second)
		offset := expiry.In(time.FixedZone("test", -3*60*60))
		path := writePolicy(t, queryGrant+fmt.Sprintf("expires_at=%q\nlimits.timeout_ms=5000", offset.Format(time.RFC3339Nano)))
		p, err := LoadPolicy(path)
		if err != nil {
			t.Fatal(err)
		}
		b := slowQuery{calls: make(chan context.Context, 3)}
		s, _ := connectPolicy(t, b, time.Minute, p)
		assertTools(t, s, "query")

		in := args{"sql": "SELECT 'private_value'"}
		type response struct {
			result *mcp.CallToolResult
			err    error
		}
		done := make(chan response, 2)
		var running []context.Context
		for range 2 {
			go func() {
				r, err := s.CallTool(t.Context(), &mcp.CallToolParams{Name: "query", Arguments: in})
				done <- response{r, err}
			}()
			synctest.Wait()
			if len(b.calls) != 1 {
				t.Fatal("concurrent query never started")
			}
			ctx := <-b.calls
			if deadline, ok := ctx.Deadline(); !ok || !deadline.Equal(expiry) {
				t.Fatalf("deadline %v, want %v", deadline, expiry)
			}
			running = append(running, ctx)
			time.Sleep(time.Second)
		}
		if len(done) != 0 {
			t.Fatal("call ended before expiry")
		}
		time.Sleep(time.Until(expiry))
		synctest.Wait()
		for _, ctx := range running {
			if ctx.Err() != context.DeadlineExceeded {
				t.Fatal("expiry did not cancel a query")
			}
			res := <-done
			if res.err != nil || !res.result.IsError || res.result.StructuredContent != nil ||
				res.result.Meta["error"].(map[string]any)["code"] != "permission_denied" ||
				res.result.Content[0].(*mcp.TextContent).Text != errExpired.Error() {
				t.Fatalf("unsafe expiry response: %v %v", res.result, res.err)
			}
		}
		assertTools(t, s)
		checkToolError(t, s, "query", in, "permission_denied", "check_permissions")
		checkToolError(t, s, "query", args{"sql": "private_value", "page_token": "private_value"}, "permission_denied", "check_permissions")
		if len(b.calls) != 0 {
			t.Fatal("expired request reached the backend")
		}
		// Recheck a previously loaded policy as well as the file on disk.
		var out bytes.Buffer
		if err := Serve(t.Context(), b, "test", time.Second, strings.NewReader(""), &out, p); out.Len() != 0 || errcode.Classify(err, errcode.Failed) != errcode.PermissionDenied {
			t.Fatalf("expired policy started a server: %v", err)
		}
		if p, err := LoadPolicy(path); p != nil || errcode.Classify(err, errcode.Failed) != errcode.PermissionDenied {
			t.Fatalf("reloaded an expired policy: %v", err)
		}
	})
}

func TestPolicyTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := loadPolicy(t, queryGrant+"limits.timeout_ms=500")
		for _, cli := range []time.Duration{100 * time.Millisecond, time.Minute} {
			b := slowQuery{calls: make(chan context.Context, 2)}
			s, _ := connectPolicy(t, b, cli, p)
			for range 2 {
				start := time.Now()
				checkToolError(t, s, "query", args{"sql": "SELECT 1"}, "timeout", "review_timeout")
				if time.Since(start) != min(cli, 500*time.Millisecond) || (<-b.calls).Err() != context.DeadlineExceeded {
					t.Fatal("wrong per-call timeout")
				}
			}
		}
	})
}

func assertPageSchema(t *testing.T, s *mcp.ClientSession, maximum int) {
	t.Helper()
	list, err := s.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range list.Tools {
		var schema struct {
			Properties map[string]struct{ Maximum, Default int }
		}
		data, err := json.Marshal(tool.InputSchema)
		if err != nil || json.Unmarshal(data, &schema) != nil {
			t.Fatalf("invalid input schema for %s", tool.Name)
		}
		limit := schema.Properties["limit"]
		if limit.Maximum != maximum || limit.Default != min(20, maximum) {
			t.Fatalf("%s advertised %+v", tool.Name, limit)
		}
	}
}

func TestPolicyPageLimits(t *testing.T) {
	const sql = "SELECT id FROM orders ORDER BY id"
	p := loadPolicy(t, queryGrant+"[limits]\nmax_rows=2\nmax_bytes=256")
	s, _ := connectPolicy(t, demo(t), time.Second, p)
	assertTools(t, s, "query")
	assertPageSchema(t, s, 2)
	for _, name := range []string{"max_bytes", "max_rows", "timeout_ms", "expires_at", "limits"} {
		checkToolError(t, s, "query", args{"sql": sql, name: 300}, "invalid_input", "correct_input")
	}
	checkToolError(t, s, "query", args{"sql": sql, "limit": 3}, "invalid_input", "correct_input")
	if got := call(t, s, "query", args{"sql": sql}, false); !strings.Contains(got, `"row_count":2`) || !strings.Contains(got, `"truncated":true`) {
		t.Fatal(got)
	}
	first := call(t, s, "query", args{"sql": sql, "page": true, "limit": 1}, false)
	var page queryResult
	if json.Unmarshal([]byte(first), &page) != nil || page.RowCount != 1 || page.NextPageToken == "" {
		t.Fatal("invalid first page")
	}
	checkToolError(t, s, "query", args{"sql": sql, "page_token": page.NextPageToken, "limit": 3}, "invalid_input", "correct_input")
	second := call(t, s, "query", args{"sql": sql, "page_token": page.NextPageToken}, false)
	if json.Unmarshal([]byte(second), &page) != nil || page.RowCount != 2 || !page.Truncated || *page.Rows[0][0] != "102" {
		t.Fatal("continuation did not honor a fresh page limit")
	}
	loose, _ := connectPolicy(t, demo(t), time.Second, loadPolicy(t, queryGrant+"limits.max_rows=1000000\nlimits.max_bytes=268435456"))
	assertPageSchema(t, loose, db.MaxPageSize)
	checkToolError(t, loose, "query", args{"sql": sql, "limit": 201}, "invalid_input", "correct_input")
	checkToolError(t, loose, "query", args{"sql": "SELECT hex(zeroblob(524289))"}, "invalid_input", "correct_input")
}

func TestPolicyCatalogLimits(t *testing.T) {
	p := loadPolicy(t, `profile="reader"
mode="catalog"
tools=["schemas","tables","context"]
catalog=[{schema="main",table="orders"},{schema="main",table="pending_orders"}]
[limits]
max_rows=1
max_bytes=1024`)
	s, _ := connectPolicy(t, demo(t), time.Second, p)
	assertTools(t, s, "context", "schemas", "tables")
	assertPageSchema(t, s, 1)
	deniedTool(t, s, "query")
	for _, name := range []string{"schemas", "tables", "context"} {
		checkToolError(t, s, name, args{"limit": 2}, "invalid_input", "correct_input")
	}
	if got := call(t, s, "tables", args{}, false); got != `{"tables":[{"is_view":false,"name":"orders","schema":"main"}],"truncated":true}` {
		t.Fatal(got)
	}
	if got := call(t, s, "tables", args{"offset": 1}, false); got != `{"tables":[{"is_view":true,"name":"pending_orders","schema":"main"}],"truncated":false}` {
		t.Fatal(got)
	}
	if got := call(t, s, "context", args{}, false); strings.Contains(got, "customers") || !strings.Contains(got, `"total_tables":2,"truncated":true`) {
		t.Fatal(got)
	}
}

func TestPolicyStructuredBytes(t *testing.T) {
	const grant = "profile='reader'\nmode='database-role'\ntools=['query','ping','describe']\n"
	const result = `{"columns":["x"],"row_count":1,"rows":[["São"]],"truncated":false}`
	s, _ := connectPolicy(t, demo(t), time.Second, loadPolicy(t, grant+fmt.Sprintf("limits.max_bytes=%d", len(result))))
	if got := call(t, s, "query", args{"sql": "SELECT 'São' AS x"}, false); got != result {
		t.Fatal(got)
	}
	for _, sql := range []string{"SELECT 'São!' AS x", "SELECT '&&' AS x", "SELECT 'private_value' || hex(zeroblob(64))", "SELECT id FROM orders ORDER BY id"} {
		checkToolError(t, s, "query", args{"sql": sql, "limit": 1, "page": strings.Contains(sql, "ORDER BY")}, "invalid_input", "correct_input")
	}
	checkToolError(t, s, "describe", args{"table": "orders"}, "invalid_input", "correct_input")
	call(t, s, "ping", args{}, false)
}
