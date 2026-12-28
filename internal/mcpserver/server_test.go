package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lealencar/lazydb/internal/db"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func demo(t *testing.T) db.Backend {
	t.Helper()
	pool, err := db.Open(t.Context(), db.DemoDSN, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// Exercise the actual stdio transport, including initialize and initialized.
// A stray greeting on stdout would break the client's JSON-RPC decoder.
func connect(t *testing.T, pool db.Backend, timeout time.Duration) (*mcp.ClientSession, context.CancelFunc) {
	t.Helper()
	return connectPolicy(t, pool, timeout, nil)
}

func connectPolicy(t *testing.T, pool db.Backend, timeout time.Duration, policy *Policy) (*mcp.ClientSession, context.CancelFunc) {
	t.Helper()
	return connectContext(t, context.Background(), pool, timeout, policy)
}
func connectContext(t *testing.T, parent context.Context, pool db.Backend, timeout time.Duration, policy *Policy) (*mcp.ClientSession, context.CancelFunc) {
	t.Helper()
	return connectStdio(t, parent, func(ctx context.Context, in io.Reader, out io.Writer) error {
		return Serve(ctx, pool, "test", timeout, in, out, policy)
	})
}

func connectStdio(t *testing.T, parent context.Context, serve func(context.Context, io.Reader, io.Writer) error) (*mcp.ClientSession, context.CancelFunc) {
	t.Helper()
	stdin, toServer := io.Pipe()
	fromServer, stdout := io.Pipe()
	ctx, cancel := context.WithTimeout(parent, 10*time.Second)
	done := make(chan error, 1)
	go func() {
		err := serve(ctx, stdin, stdout)
		stdout.Close()
		done <- err
	}()
	c := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1"}, nil)
	s, err := c.Connect(ctx, &mcp.IOTransport{Reader: fromServer, Writer: toServer}, &mcp.ClientSessionOptions{ProtocolVersion: "2025-06-18"})
	t.Cleanup(func() {
		defer cancel()
		// A cancelled client call returns before the server finishes writing
		// its response. Signal EOF on stdin and keep draining stdout until exit.
		toServer.Close()
		if s != nil {
			defer s.Close()
		}
		select {
		case err := <-done:
			if err != nil && !errors.Is(err, context.Canceled) {
				t.Errorf("Serve: %v", err)
			}
		case <-time.After(2 * time.Second):
			t.Error("server did not stop")
		}
	})

	if err != nil {
		t.Fatal(err)
	}
	return s, cancel
}

type args = map[string]any

func call(t *testing.T, s *mcp.ClientSession, name string, a args, wantError bool) string {
	t.Helper()
	r, err := s.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: a})
	if err != nil {
		t.Fatal(err)
	}
	if r.IsError != wantError || len(r.Content) != 1 {
		t.Fatalf("%s(%v): unexpected tool result %+v", name, a, r)
	}
	text := r.Content[0].(*mcp.TextContent).Text
	if wantError {
		if text == "" || strings.Contains(text, "private_value") || r.StructuredContent != nil {
			t.Fatalf("unsafe error: %q", text)
		}
	} else {
		data, err := json.Marshal(r.StructuredContent)
		if err != nil || string(data) != text {
			t.Fatalf("structured result %s differs from text %s: %v", data, text, err)
		}
	}
	return text
}

func TestInitializeAndListTools(t *testing.T) {
	s, _ := connect(t, demo(t), time.Second)
	init := s.InitializeResult()
	if init.ProtocolVersion != "2025-06-18" || init.ServerInfo.Name != "lazydb" || init.ServerInfo.Version != "test" || init.Capabilities.Tools == nil {
		t.Fatalf("initialize: %+v", init)
	}
	list, err := s.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range list.Tools {
		if tool.Annotations == nil || !tool.Annotations.ReadOnlyHint || tool.InputSchema == nil || tool.OutputSchema == nil {
			t.Errorf("missing annotations or schemas: %+v", tool)
		}
		names = append(names, tool.Name)
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{"context", "describe", "join", "ping", "query", "schemas", "tables"}) {
		t.Fatalf("tools: %v", names)
	}
	deniedTool(t, s, "propose_export")
}

func TestToolCalls(t *testing.T) {
	s, _ := connect(t, demo(t), time.Second)
	for _, tc := range []struct {
		name string
		in   args
		want string
	}{
		{"ping", args{}, `{"driver":"sqlite","schema":"main"}`},
		{"schemas", args{}, `{"schemas":["main"],"truncated":false}`},
		{"tables", args{"schema": "main", "limit": 1, "offset": 1}, `{"tables":[{"is_view":false,"name":"orders","schema":"main"}],"truncated":true}`},
		{"tables", args{"offset": 2}, `{"tables":[{"is_view":true,"name":"pending_orders","schema":"main"}],"truncated":false}`},
		{"tables", args{"offset": 3}, `{"tables":[],"truncated":false}`},
		{"query", args{"sql": "SELECT NULL AS x, '' AS x, 'NULL', 9007199254740993, city FROM customers ORDER BY customer_id", "limit": 1},
			`{"columns":["x","x","'NULL'","9007199254740993","city"],"row_count":1,"rows":[[null,"","NULL","9007199254740993","São Paulo"]],"truncated":true}`},
		{"query", args{"sql": "SELECT id FROM orders WHERE 0"}, `{"columns":["id"],"row_count":0,"rows":[],"truncated":false}`},
	} {
		if got := call(t, s, tc.name, tc.in, false); got != tc.want {
			t.Errorf("%s(%v) = %s, want %s", tc.name, tc.in, got, tc.want)
		}
	}
	data := call(t, s, "describe", args{"table": "orders"}, false)
	var d description
	if err := json.Unmarshal([]byte(data), &d); err != nil {
		t.Fatal(err)
	}
	if d.Schema != "main" || d.Table != "orders" || len(d.Columns) != 4 || !d.Columns[0].IsPrimary ||
		len(d.Indexes) != 1 || d.Indexes[0].Name != "orders_customer" || len(d.ForeignKeys) != 1 ||
		d.ForeignKeys[0].Table != "customers" || d.ForeignKeys[0].Schema != "main" ||
		!slices.Equal(d.ForeignKeys[0].Columns, []string{"customer_id"}) || !slices.Equal(d.ForeignKeys[0].References, []string{"customer_id"}) {
		t.Fatalf("describe: %s", data)
	}
}

func TestQueryLimits(t *testing.T) {
	s, _ := connect(t, demo(t), time.Second)
	in := args{"sql": "SELECT a.id FROM orders a CROSS JOIN orders b CROSS JOIN orders c"}
	for _, want := range []int{20, 200} {
		if want == 200 {
			in["limit"] = want
		}
		var r queryResult
		data := call(t, s, "query", in, false)
		if err := json.Unmarshal([]byte(data), &r); err != nil {
			t.Fatal(err)
		}
		if len(r.Rows) != want || r.RowCount != want || !r.Truncated {
			t.Fatalf("expected %d rows and truncation, got %s", want, data)
		}
	}
}

func TestToolErrors(t *testing.T) {
	s, _ := connect(t, demo(t), 5*time.Second)
	for _, in := range []args{
		{"sql": "SELECT 1", "dsn": "private_value"},
		{"sql": "SELECT 1", "limit": "private_value"},
		{"sql": "SELECT 1", "limit": -1}, {"sql": "SELECT 1", "limit": 0}, {"sql": "SELECT 1", "limit": 201},
		{"sql": "DELETE FROM orders"}, {"sql": "WITH x AS (SELECT 1) DELETE FROM orders"},
		{"sql": "SELECT 1; SELECT 2"}, {"sql": "ATTACH DATABASE 'private_value' AS other"},
		{"sql": "SELECT * FROM private_value"}, {"sql": "SELECT hex(zeroblob(524288))"}, {"sql": "SELECT hex(zeroblob(524289))"},
		{"sql": " "}, {},
	} {
		call(t, s, "query", in, true)
	}
	call(t, s, "schemas", args{"offset": -1}, true)
	call(t, s, "ping", args{"conn": "private_value"}, true)
	call(t, s, "ping", args{"connection": "private_value"}, true)
	call(t, s, "describe", args{"table": "private_value"}, true)
	if _, err := s.CallTool(t.Context(), &mcp.CallToolParams{Name: "private_value"}); err == nil || strings.Contains(err.Error(), "private_value") {
		t.Fatalf("unexpected unknown tool error: %v", err)
	}
	got := call(t, s, "query", args{"sql": "SELECT count(*) AS n FROM orders"}, false)
	if !strings.Contains(got, `"rows":[["7"]]`) {
		t.Fatalf("demo changed after rejected calls: %s", got)
	}
}

type waitingBackend struct {
	db.Backend
	started chan struct{}
	stopped chan error
}

func (b *waitingBackend) ReadQuery(ctx context.Context, _ string, _ int) (*db.QueryResult, error) {
	return nil, b.wait(ctx)
}

func (b *waitingBackend) ListForeignKeys(ctx context.Context, _, _ string) ([]db.ForeignKey, error) {
	return nil, b.wait(ctx)
}

func (b *waitingBackend) wait(ctx context.Context) error {
	close(b.started)
	<-ctx.Done()
	b.stopped <- ctx.Err()
	return ctx.Err()
}

func TestCancellation(t *testing.T) {
	for name, in := range map[string]args{
		"query":   {"sql": "SELECT 1"},
		"context": {"table": "orders"},
		"join":    {"from": "customers", "to": "orders"},
	} {
		t.Run(name, func(t *testing.T) { testCancellation(t, name, in) })
	}
}

func testCancellation(t *testing.T, name string, in args) {
	for _, mode := range []string{"timeout", "request", "shutdown"} {
		t.Run(mode, func(t *testing.T) {
			b := &waitingBackend{demo(t), make(chan struct{}), make(chan error, 1)}
			timeout := time.Minute
			if mode == "timeout" {
				timeout = 100 * time.Millisecond
			}
			s, stop := connect(t, b, timeout)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			done := make(chan struct{})
			go func() {
				defer close(done)
				r, err := s.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: in})
				if mode == "timeout" {
					if err != nil || !r.IsError || !strings.Contains(r.Content[0].(*mcp.TextContent).Text, "timed out") {
						t.Errorf("timeout: %+v, %v", r, err)
					} else if fields, ok := r.Meta["error"].(map[string]any); !ok || fields["code"] != "timeout" ||
						fields["category"] != "timeout" || fields["hint"] == nil || fields["retryable"] != nil {
						t.Error("missing timeout diagnostic or unexpected retry advice")
					}
				}
			}()
			select {
			case <-b.started:
			case <-time.After(2 * time.Second):
				t.Fatal("database operation never started")
			}
			want := context.Canceled
			switch mode {
			case "request":
				cancel()
			case "shutdown":
				stop()
			case "timeout":
				want = context.DeadlineExceeded
			}
			select {
			case err := <-b.stopped:
				if !errors.Is(err, want) {
					t.Fatalf("backend got %v, want %v", err, want)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("database operation was not cancelled")
			}
			<-done
			if mode != "shutdown" {
				call(t, s, "ping", args{}, false)
			}
		})
	}
}

func TestBadTransport(t *testing.T) {
	var out bytes.Buffer
	err := Serve(t.Context(), demo(t), "test", time.Second, strings.NewReader("private_value\n"), &out, nil)
	if err == nil || strings.Contains(err.Error(), "private_value") || out.Len() != 0 {
		t.Fatalf("unexpected transport error %v, output %q", err, &out)
	}
}
