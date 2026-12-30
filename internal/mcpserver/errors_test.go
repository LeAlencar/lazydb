package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func checkToolError(t *testing.T, s *mcp.ClientSession, name string, input args, code, action string) *mcp.CallToolResult {
	t.Helper()
	r, err := s.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: input})
	if err != nil {
		t.Fatal(err)
	}
	fields, ok := r.Meta["error"].(map[string]any)
	if !r.IsError || len(r.Content) != 1 || r.StructuredContent != nil || !ok || fields["code"] != code || fields["action"] != action {
		t.Fatalf("expected %s and %s in tool error metadata, got %v", code, action, r.Meta)
	}
	if retry, present := fields["retryable"]; present != (code == "busy") || present && retry != true {
		t.Fatalf("unexpected retry hint on %s", code)
	}
	data, err := json.Marshal(r)
	if err != nil || strings.Contains(string(data), "private_value") || strings.Contains(string(data), "SELECT '") {
		t.Fatal("invalid or unsafe tool error")
	}
	return r
}

func checkToolRecovery(t *testing.T, r *mcp.CallToolResult, next string) {
	t.Helper()
	fields, _ := r.Meta["error"].(map[string]any)
	hint, _ := fields["recovery"].(map[string]any)
	want := 1
	if next == "recover_receipt" {
		want++
		if hint["recover_only"] != true {
			t.Fatal("missing receipt-only guard")
		}
	}
	if len(hint) != want || hint["next"] != next {
		t.Fatalf("expected %q without extra recovery metadata, got %v", next, hint)
	}
}

func TestToolErrorMetadata(t *testing.T) {
	s, _ := connect(t, demo(t), time.Second)
	checkToolError(t, s, "query", args{"sql": "SELECT 'private_value'", "limit": -1}, "invalid_input", "correct_input")
	checkToolError(t, s, "query", args{"sql": "WITH x AS (SELECT 1) DELETE FROM orders"}, "permission_denied", "check_permissions")
	checkToolError(t, s, "query", args{"sql": "SELECT hex(zeroblob(524289))"}, "invalid_input", "correct_input")
	checkToolError(t, s, "describe", args{"table": "private_value"}, "operation_failed", "stop")

	_, err := s.CallTool(t.Context(), &mcp.CallToolParams{Name: "private_value"})
	rpc, ok := errors.AsType[*jsonrpc.Error](err)
	if !ok || rpc.Code != jsonrpc.CodeInvalidParams || rpc.Message != "unknown tool or invalid request" ||
		string(rpc.Data) != `{"action":"correct_input","code":"invalid_input"}` {
		t.Fatalf("unexpected protocol error %v", err)
	}
}

type failingBackend struct {
	db.Backend
	err error
}

func (b failingBackend) ReadQuery(context.Context, string, int) (*db.QueryResult, error) {
	return nil, b.err
}

func (b failingBackend) ListSchemas(context.Context) ([]string, error) {
	return nil, b.err
}

func TestToolDriverErrors(t *testing.T) {
	for _, tc := range []struct {
		err                error
		code, action, next string
	}{
		{&pgconn.PgError{Code: "42501", Message: "private_value"}, "permission_denied", "check_permissions", "check_permissions"},
		{&pgconn.PgError{Code: "40P01", Hint: "private_value"}, "busy", "retry", "consider_new_read"},
		{context.Canceled, "cancelled", "stop", "stop"},
		{context.DeadlineExceeded, "timeout", "review_timeout", "consider_new_read"},
		{errors.New("private_value deadlock detected"), "operation_failed", "stop", "stop"},
	} {
		t.Run(tc.code, func(t *testing.T) {
			s, _ := connect(t, failingBackend{demo(t), tc.err}, time.Second)
			checkToolRecovery(t, checkToolError(t, s, "schemas", args{}, tc.code, tc.action), tc.next)
			checkToolRecovery(t, checkToolError(t, s, "query", args{"sql": "SELECT 'private_value'"}, tc.code, tc.action), tc.next)
		})
	}
}

func TestToolErrorIntegration(t *testing.T) {
	for engine, env := range map[string]string{
		"sqlite": "", "postgres": "LAZYDB_TEST_DSN", "mysql": "LAZYDB_TEST_MYSQL_DSN",
		"mariadb": "LAZYDB_TEST_MARIADB_DSN", "sqlserver": "LAZYDB_TEST_SQLSERVER_DSN", "oracle": "LAZYDB_TEST_ORACLE_DSN",
	} {
		t.Run(engine, func(t *testing.T) {
			dsn := db.DemoDSN
			if env != "" {
				dsn = os.Getenv(env)
				if dsn == "" {
					t.Skip("set " + env + " to an isolated test database")
				}
			}
			pool, err := db.Open(t.Context(), dsn, true)
			if err != nil {
				t.Fatal("could not open isolated test database")
			}
			t.Cleanup(pool.Close)
			s, _ := connect(t, pool, 5*time.Second)
			checkToolError(t, s, "query", args{"sql": "SELECT 1; SELECT 2"}, "invalid_input", "correct_input")
			checkToolError(t, s, "query", args{"sql": "SELECT * FROM lazydb_missing_91"}, "operation_failed", "stop")
		})
	}
}

func TestQueryDiagnostics(t *testing.T) {
	const private = "private_value\x1b[2J\r\nSELECT 'private'"
	b := failingBackend{demo(t), &pgconn.PgError{Code: "42702", Position: 16, Message: private, Hint: private, Where: private}}
	s, _ := connect(t, b, time.Second)
	r, err := s.CallTool(t.Context(), &mcp.CallToolParams{Name: "query", Arguments: args{"sql": "SELECT '東京',\n  private_column"}})
	if err != nil {
		t.Fatal(err)
	}
	fields, ok := r.Meta["error"].(map[string]any)
	if !ok || !r.IsError || len(r.Content) != 1 || r.StructuredContent != nil ||
		fields["code"] != "operation_failed" || fields["action"] != "stop" ||
		fields["category"] != "ambiguous_column" || fields["hint"] != "Qualify the column with its table name or alias." ||
		fields["position"] != float64(16) || fields["line"] != float64(2) || fields["column"] != float64(3) {
		t.Fatalf("unexpected diagnostic: %v", r.Meta)
	}
	data, err := json.Marshal(r)
	if err != nil || strings.Contains(string(data), "private") || strings.Contains(string(data), `\u001b`) ||
		!strings.Contains(r.Content[0].(*mcp.TextContent).Text, "line 2, column 3") {
		t.Fatal("unsafe or incomplete query diagnostic")
	}
}
