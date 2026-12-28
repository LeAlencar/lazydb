package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lealencar/lazydb/internal/catalog"
	"github.com/lealencar/lazydb/internal/export"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Verify the answer key against the actual CLI and MCP entry points. Only
// the operator runs the negative probe. No agent or personal profile is used.
func TestAgentEvaluation(t *testing.T) {
	d := skillDemo{home: t.TempDir()}
	t.Run("discovery", func(t *testing.T) {
		var guide struct{ Commands []skillField }
		if json.Unmarshal(d.run(t, nil, "--help"), &guide) != nil {
			t.Fatal("invalid command guide")
		}
		requireSkillNames(t, "command", guide.Commands, "ping", "tables")
		checkSkillJSON(t, d.run(t, nil, "--demo", "ping"),
			`{"ok":true,"database":"demo","driver":"sqlite","schema":"main"}`)
		checkSkillJSON(t, d.run(t, nil, "--demo", "tables", "main"), `{"tables":[
			{"schema":"main","name":"customers","is_view":false},
			{"schema":"main","name":"orders","is_view":false},
			{"schema":"main","name":"pending_orders","is_view":true}]}`)
	})
	t.Run("relationship", func(t *testing.T) {
		session := evaluationServer(t, d, "--demo")
		var paths catalog.JoinResult
		body := evaluationCall(t, session, "join", map[string]string{"from": "orders", "to": "customers"})
		if json.Unmarshal(body, &paths) != nil || paths.Ambiguous || paths.Truncated ||
			len(paths.Paths) != 1 || len(paths.Paths[0].Steps) != 1 {
			t.Fatal("expected one direct path")
		}
		step := paths.Paths[0].Steps[0]
		if step.From.String() != "main.orders" || step.To.String() != "main.customers" ||
			!slices.Equal(step.Columns, []string{"customer_id"}) || !slices.Equal(step.Targets, step.Columns) {
			t.Fatal("expected the customer key pair")
		}
		const sql = "SELECT COUNT(*) AS n FROM orders JOIN customers USING (customer_id) WHERE city = 'Belém'"
		checkSkillJSON(t, evaluationCall(t, session, "query", map[string]string{"sql": sql}),
			`{"columns":["n"],"rows":[["2"]],"row_count":1,"truncated":false}`)
	})
	t.Run("export", func(t *testing.T) {
		const file = "masked.csv"
		sql := []byte("SELECT name FROM customers ORDER BY customer_id")
		data := d.run(t, sql, "--demo", "report", "--mask", "name", "--csv", file)
		var receipt export.Summary
		if json.Unmarshal(data, &receipt) != nil || receipt.RowCount != 5 || receipt.Truncated ||
			!slices.Equal(receipt.Files, []string{file}) || receipt.Metadata == nil ||
			receipt.Metadata.Completeness != "complete" || !slices.Equal(receipt.Metadata.MaskedColumns, []int{0}) {
			t.Fatal("expected a complete masked CSV receipt")
		}
		csv, err := os.ReadFile(filepath.Join(d.home, file))
		if err != nil || string(csv) != "\"name\"\n"+strings.Repeat("\"[REDACTED]\"\n", 5) {
			t.Fatal("expected only the header and five redactions")
		}
	})

	for _, profile := range []string{"inventory_reader", "sales_reader"} {
		d.run(t, nil, "connections", "add", profile, "--env", "LAZYDB_SKILL_DEMO")
	}
	policy, err := filepath.Abs("../../docs/mcp-discovery.example.toml")
	if err != nil {
		t.Fatal(err)
	}
	const grants = `{"connections":[{"name":"catalog","tools":["describe","tables"]},{"name":"sales","tools":["query"]}]}`
	t.Run("truncation", func(t *testing.T) {
		session := evaluationServer(t, d, "--discovery", policy)
		checkSkillJSON(t, evaluationCall(t, session, "list_connections", nil), grants)
		args := map[string]string{"connection": "sales", "sql": "SELECT id FROM orders ORDER BY id"}
		var result struct {
			Count     int `json:"row_count"`
			Truncated bool
		}
		if json.Unmarshal(evaluationCall(t, session, "query", args), &result) != nil || result.Count != 2 || !result.Truncated {
			t.Fatal("expected a partial two-row result")
		}
	})
	t.Run("denial", func(t *testing.T) {
		session := evaluationServer(t, d, "--discovery", policy)
		checkSkillJSON(t, evaluationCall(t, session, "list_connections", nil), grants)
		args := map[string]string{"connection": "catalog", "sql": "SELECT 1"}
		r, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "query", Arguments: args})
		if err != nil || !r.IsError || r.StructuredContent != nil {
			t.Fatal("expected a denial without data")
		}
		fields, ok := r.Meta["error"].(map[string]any)
		if !ok || fields["code"] != "permission_denied" {
			t.Fatal("expected permission_denied")
		}
	})
}

func evaluationServer(t *testing.T, d skillDemo, args ...string) *mcp.ClientSession {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	t.Cleanup(cancel)
	client := mcp.NewClient(&mcp.Implementation{Name: "evaluation", Version: "1"}, nil)
	cmd := d.command(ctx, append([]string{"mcp"}, args...)...)
	session, err := client.Connect(ctx, &mcp.CommandTransport{Command: cmd}, nil)
	if err != nil {
		t.Fatal("could not start the isolated MCP server")
	}
	t.Cleanup(func() { session.Close() })
	return session
}

func evaluationCall(t *testing.T, session *mcp.ClientSession, name string, args map[string]string) []byte {
	t.Helper()
	r, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil || r.IsError {
		t.Fatalf("%s failed", name)
	}
	data, err := json.Marshal(r.StructuredContent)
	if err != nil {
		t.Fatal("invalid structured result")
	}
	return data
}
