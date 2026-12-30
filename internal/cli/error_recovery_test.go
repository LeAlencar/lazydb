package cli

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/errcode"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func checkCLIRecovery(t *testing.T, msg, next string) {
	t.Helper()
	var result struct {
		Error struct{ Recovery json.RawMessage }
	}
	if json.Unmarshal([]byte(msg), &result) != nil || string(result.Error.Recovery) != `{"next":"`+next+`"}` {
		t.Fatalf("expected only %q in CLI recovery, got %s", next, result.Error.Recovery)
	}
}

// Use the v0.8.0 control fields alone, ignoring any new object members.
type recoveryReaderV080 struct {
	Code, Action, Category string
	Retryable              *bool
}

func TestErrorRecoveryCLIAndMCP(t *testing.T) {
	isolatedCLI(t)
	t.Setenv("RECOVERY_DEMO", db.DemoDSN)
	run(t, "", 0, "connections", "add", "reader", "--env", "RECOVERY_DEMO")
	session := liveGrantCLI(t, createTestGrant(t).ID)
	s := readCommandHelp(t, "query").ErrorSchema
	for _, tc := range []struct {
		sql                string
		exit               int
		code, action, next string
	}{
		{"", 2, "invalid_input", "correct_input", "correct_input"},
		{"WITH x AS (SELECT 'private_value') DELETE FROM orders", 1, "permission_denied", "check_permissions", "check_permissions"},
		{"SELECT missing_column, 'private_value' FROM orders", 1, "operation_failed", "stop", "stop"},
	} {
		t.Run(tc.code, func(t *testing.T) {
			_, msg := run(t, tc.sql, tc.exit, "--demo", "query", "--json")
			checkErrorCode(t, msg, tc.code, tc.action)
			checkCLIRecovery(t, msg, tc.next)
			checkHelpSchema(t, s, msg, true)
			args := map[string]string{}
			if tc.sql != "" {
				args["sql"] = tc.sql
			}
			result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "query", Arguments: args})
			if err != nil || !result.IsError || result.StructuredContent != nil || len(result.Content) != 1 {
				t.Fatal("expected a single MCP error", err)
			}
			meta, err := json.Marshal(result.Meta)
			if err != nil || strings.Contains(string(meta)+msg, "private_value") {
				t.Fatal("unsafe diagnostic")
			}
			checkCLIRecovery(t, string(meta), tc.next)
			var cli, tool struct{ Error recoveryReaderV080 }
			if json.Unmarshal([]byte(msg), &cli) != nil || json.Unmarshal(meta, &tool) != nil ||
				cli != tool || cli.Error.Code != tc.code || cli.Error.Action != tc.action || cli.Error.Retryable != nil {
				t.Fatal("v0.8.0 readers disagree about the failure")
			}
		})
	}
}

func TestErrorRecoveryCLI(t *testing.T) {
	isolatedCLI(t)
	t.Chdir(t.TempDir())
	for _, tc := range []struct {
		input, next string
		args        []string
	}{
		{"", "consider_new_read", []string{"--demo", "ping", "--timeout", "1ns"}},
		{"SELECT 1", "inspect_outputs", []string{"--demo", "report", "--csv", "private_path.csv", "--timeout", "1ns"}},
		{"SELECT id FROM orders", "review_completeness", []string{"--demo", "report", "--csv", "private_path.csv", "--require-complete", "--limit", "1"}},
		{`[{"id":"private_value"}]`, "review_completeness", []string{"render", "--csv", "private_path.csv", "--require-complete"}},
	} {
		_, msg := run(t, tc.input, 1, append(tc.args, "--json")...)
		checkCLIRecovery(t, msg, tc.next)
	}
}

func TestErrorRecoveryCompatibility(t *testing.T) {
	isolatedCLI(t)
	guide, _ := run(t, "", 0, "--help", "--json")
	if !strings.Contains(guide, "error.recovery.next") || !strings.Contains(guide, "_meta.error.recovery.next") {
		t.Fatal("missing recovery guidance")
	}
	s := readCommandHelp(t, "query").ErrorSchema
	const legacy = `{"error":{"code":"busy","action":"retry","retryable":true,"message":"fixture"}}`
	checkHelpSchema(t, s, legacy, true)
	for _, extra := range []string{`{}`, `{"next":"retry"}`, `{"next":"stop","path":"private_path"}`} {
		checkHelpSchema(t, s, strings.Replace(legacy, "}}", `,"recovery":`+extra+`}}`, 1), false)
	}
	var buf bytes.Buffer
	d := errcode.Diagnose(&pgconn.PgError{Code: "40001", Message: "private_value"}, "SELECT 'private_value'")
	reportFor(&buf, true, 1, d, errcode.Read)
	checkCLIRecovery(t, buf.String(), "consider_new_read")
	var old struct{ Error recoveryReaderV080 }
	if json.Unmarshal(buf.Bytes(), &old) != nil || old.Error.Code != "busy" || old.Error.Action != "retry" ||
		old.Error.Category != "busy" || old.Error.Retryable == nil || !*old.Error.Retryable {
		t.Fatal("changed the v0.8.0 contention diagnostic")
	}
	buf.Reset()
	reportFor(&buf, true, 1, d, errcode.Export)
	checkErrorCode(t, buf.String(), "busy", "retry")
	checkCLIRecovery(t, buf.String(), "inspect_outputs")
}
