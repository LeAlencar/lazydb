package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"maps"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/lealencar/lazydb/internal/testutil"
)

var captureAgentJSON = flag.Bool("capture-agent-json", false, "write a new JSON compatibility candidate for review")
var agentJSONDigest = regexp.MustCompile("^[0-9a-f]{64}$")

func TestAgentJSONCompatibility(t *testing.T) {
	dir, err := filepath.Abs("testdata/json-compat")
	if err != nil {
		t.Fatal(err)
	}
	isolatedCLI(t)
	t.Chdir(testutil.RealTempDir(t))

	// Keep invocations in source. Baselines are data only, never commands.
	got := map[string]any{}
	capture := agentJSONRecorder(t, got)
	capture("brief", "", "help", "--brief")
	capture("scoped", "", "help", "query")
	capture("query", "SELECT 42 AS id, NULL AS value, '' AS value, 'NULL' AS value, '東京' AS label", "--demo", "query")
	capture("truncated", "SELECT id FROM orders ORDER BY id", "--demo", "query", "--limit", "2")
	capture("usage", "SELECT 1", "--demo", "query", "--limit", "0")
	capture("failure", "SELECT missing_column FROM orders", "--demo", "query")
	capture("context", "", "--demo", "context", "main", "--table", "orders", "--depth", "0")
	capture("report", "SELECT id, customer_id FROM orders ORDER BY id LIMIT 2", "--demo", "report",
		"--csv", "orders.csv", "--manifest", "delivery.json", "--mask", "customer_id")
	capture("verify", "", "report", "verify", "delivery.json", "--require-mask", "1")
	capture("missing_mask", "", "report", "verify", "delivery.json", "--require-mask", "0")
	checkAgentJSONBaseline(t, dir, "v0.7.0", got)
}

func agentJSONRecorder(t *testing.T, got map[string]any) func(string, string, ...string) []byte {
	return func(name, sql string, args ...string) []byte {
		t.Helper()
		var stdout, stderr bytes.Buffer
		code := Run(t.Context(), "test", append(args, "--json"), strings.NewReader(sql), &stdout, &stderr)
		stream := func(label string, buf *bytes.Buffer) any {
			t.Helper()
			doc, err := agentJSONStream(buf.Bytes())
			if err != nil {
				t.Fatalf("$.%s.%s: %v", name, label, err)
			}
			return doc
		}
		got[name] = map[string]any{
			"exit":   float64(code),
			"stdout": stream("stdout", &stdout),
			"stderr": stream("stderr", &stderr),
		}
		return stdout.Bytes()
	}
}

func checkAgentJSONBaseline(t *testing.T, dir, version string, got map[string]any) {
	t.Helper()
	if *captureAgentJSON {
		f, err := os.CreateTemp(dir, "candidate-"+version+"-*.json")
		if err != nil {
			t.Fatal(err)
		}
		enc := json.NewEncoder(f)
		enc.SetIndent("", "  ")
		if err := errors.Join(enc.Encode(got), f.Close()); err != nil {
			t.Fatal(err)
		}
		t.Logf("Review %s before updating the baseline", f.Name())
	}
	data, err := os.ReadFile(filepath.Join(dir, version+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var want map[string]any
	if err := json.Unmarshal(data, &want); err != nil {
		t.Fatal(err)
	}
	if len(want) != len(got) {
		t.Fatalf("$: baseline has %d cases, ran %d", len(want), len(got))
	}
	if err := compareAgentJSON("$", want, got); err != nil {
		t.Fatal(err)
	}
}

// Only a zero-byte stream becomes null in the fixture. Reject a JSON null,
// a second document, stray logging or whitespace on an otherwise empty stream.
func agentJSONStream(data []byte) (any, error) {
	if len(data) == 0 {
		return nil, nil
	}
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil || doc == nil {
		return nil, errors.New("expected one JSON object or an empty stream")
	}
	return doc, nil
}

// Discovery sets use names instead of positions. Fixed grants must not
// widen, and an additional required input would break existing callers.
func agentJSONList(path string) (unordered, allowMore bool) {
	switch {
	case strings.HasPrefix(path, "$.brief."), strings.HasPrefix(path, "$.scoped."):
		return true, !strings.HasSuffix(path, ".type")
	case strings.HasPrefix(path, "$.capabilities.stdout.cli."),
		path == "$.plan.stdout.verified", path == "$.plan.stdout.deferred":
		return true, true
	case strings.HasPrefix(path, "$.mcp.stdout.tools.tools["):
		if strings.HasSuffix(path, ".required") {
			return true, strings.Contains(path, ".outputSchema.")
		}
		return strings.HasSuffix(path, ".type"), false
	case strings.HasPrefix(path, "$.capabilities.stdout.mcp."),
		strings.HasPrefix(path, "$.mcp.stdout.connections.structuredContent."),
		path == "$.mcp.stdout.tools.tools", path == "$.tasks.stdout.grants[0].tools":
		return true, false
	}
	return false, false
}

// Require the old fields at every depth and keep positional arrays exact.
func compareAgentJSON(path string, want, got any) error {
	if reflect.TypeOf(want) != reflect.TypeOf(got) {
		return fmt.Errorf("%s: expected %T, got %T", path, want, got)
	}
	switch w := want.(type) {
	case map[string]any:
		g := got.(map[string]any)
		for _, key := range slices.Sorted(maps.Keys(w)) {
			child := path + "." + key
			if strings.ContainsAny(key, "-$") {
				child = fmt.Sprintf("%s[%q]", path, key)
			}
			value, ok := g[key]
			if !ok {
				return fmt.Errorf("%s: missing field", child)
			}
			if err := compareAgentJSON(child, w[key], value); err != nil {
				return err
			}
		}
	case []any:
		g := got.([]any)
		discovery, allowMore := agentJSONList(path)
		if discovery && strings.HasSuffix(path, ".constraints") {
			if len(g) == 0 {
				return fmt.Errorf("%s: missing constraints", path)
			}
			for i, item := range g {
				if text, _ := item.(string); strings.TrimSpace(text) == "" {
					return fmt.Errorf("%s[%d]: expected nonempty text", path, i)
				}
			}
			return nil
		}
		if !allowMore && len(w) != len(g) {
			return fmt.Errorf("%s: expected %d entries, got %d", path, len(w), len(g))
		}
		for i, item := range w {
			j := i
			if discovery {
				key := agentDiscoveryKey(item)
				j = slices.IndexFunc(g, func(v any) bool { return agentDiscoveryKey(v) == key })
				if j < 0 {
					return fmt.Errorf("%s[%d]: missing baseline entry %q", path, i, key)
				}
			}
			if err := compareAgentJSON(fmt.Sprintf("%s[%d]", path, j), item, g[j]); err != nil {
				return err
			}
		}
	default:
		// Wording and CSV encoding may evolve independently of the JSON contract.
		switch value := got.(type) {
		case string:
			if strings.HasSuffix(path, ".sha256") && agentJSONDigest.MatchString(value) {
				return nil
			}
			for _, suffix := range []string{".description", ".example", ".message", ".hint", ".instructions"} {
				if strings.HasSuffix(path, suffix) && strings.TrimSpace(value) != "" {
					return nil
				}
			}
		case float64:
			if (strings.HasSuffix(path, ".size") || strings.HasSuffix(path, ".size_bytes")) && value > 0 && value == math.Trunc(value) {
				return nil
			}
		}
		if want != got {
			return fmt.Errorf("%s: expected %#v, got %#v", path, want, got)
		}
	}
	return nil
}

// Commands and forms use (name, id). The query error schema's oneOf
// alternatives identify the associated action and retry policy by code.
func agentDiscoveryKey(item any) string {
	if s, ok := item.(string); ok {
		return s
	}
	obj, _ := item.(map[string]any)
	if name, ok := obj["name"].(string); ok {
		id, _ := obj["id"].(string)
		return fmt.Sprintf("name=%q id=%q", name, id)
	}
	props, _ := obj["properties"].(map[string]any)
	code, _ := props["code"].(map[string]any)
	value, _ := code["const"].(string)
	return value
}

func TestAgentJSONComparator(t *testing.T) {
	for _, tc := range []struct {
		name, path, before, after, problem string
	}{
		{"new fields", "$.report.stdout",
			`{"metadata":{"masked_columns":[1]}}`, `{"metadata":{"masked_columns":[1],"limit":2},"extra":true}`, ""},
		{"new commands and wording", "$.brief.stdout",
			`{"commands":[{"name":"diff","id":"rows","description":"Old"},{"name":"query"}]}`,
			`{"commands":[{"name":"query"},{"name":"new"},{"name":"diff","id":"rows","description":"New"}]}`, ""},
		{"new flags and outputs", "$.scoped.stdout",
			`{"forms":[{"name":"query","flags":{"limit":{"type":"int"}},"outputs":["json","csv"],"constraints":["old"]}]}`,
			`{"forms":[{"name":"query","flags":{"limit":{"type":"int"},"new":{}},"outputs":["csv","new","json"],"constraints":["new"]}]}`, ""},
		{"new code", "$.scoped.stdout.error_schema",
			`{"oneOf":[{"properties":{"code":{"const":"busy"}}}]}`,
			`{"oneOf":[{"properties":{"code":{"const":"new"}}},{"properties":{"code":{"const":"busy"}}}]}`, ""},
		{"missing command form", "$.brief.stdout",
			`{"commands":[{"name":"diff","id":"rows"}]}`, `{"commands":[{"name":"diff","id":"schema"}]}`, ".commands[0]"},
		{"flag type", "$.scoped.stdout",
			`{"flags":{"page-token":{"type":"string"}}}`, `{"flags":{"page-token":{"type":"int"}}}`, `.flags["page-token"].type`},
		{"missing field", "$.context.stdout",
			`{"tables":[{"columns":[{"nullable":false}]}]}`, `{"tables":[{"columns":[{}]}]}`, ".tables[0].columns[0].nullable"},
		{"number instead of text", "$.query.stdout", `{"rows":[["42"]]}`, `{"rows":[[42]]}`, ".rows[0][0]"},
		{"lost null", "$.query.stdout", `{"rows":[["",null]]}`, `{"rows":[["","NULL"]]}`, ".rows[0][1]"},
		{"row width", "$.query.stdout", `{"rows":[["x"]]}`, `{"rows":[["x",null]]}`, ".rows[0]"},
		{"lost truncation", "$.truncated.stdout", `{"truncated":true}`, `{"truncated":false}`, ".truncated"},
		{"changed code", "$.usage.stderr",
			`{"error":{"code":"invalid_input"}}`, `{"error":{"code":"operation_failed"}}`, ".error.code"},
		{"changed action", "$.failure.stderr", `{"error":{"action":"stop"}}`, `{"error":{"action":"retry"}}`, ".error.action"},
		{"exit", "$.usage", `{"exit":2}`, `{"exit":1}`, ".exit"},
		{"unexpected result", "$.failure", `{"stdout":null}`, `{"stdout":{}}`, ".stdout"},
		{"missing diagnostic", "$.missing_mask", `{"stderr":{"error":{}}}`, `{"stderr":null}`, ".stderr"},
		{"new CLI capability", "$.capabilities.stdout.cli",
			`{"commands":["query","report deliver"]}`, `{"commands":["report deliver","new","query"]}`, ""},
		{"new plan check", "$.plan.stdout",
			`{"verified":["zip_path"]}`, `{"verified":["new","zip_path"]}`, ""},
		{"new optional tool input", "$.mcp.stdout.tools",
			`{"tools":[{"name":"query","inputSchema":{"required":["connection","sql"]}},{"name":"tables"}]}`,
			`{"tools":[{"name":"tables"},{"name":"query","inputSchema":{"properties":{"extra":{}},"required":["sql","connection"]}}]}`, ""},
		{"new MCP result field", "$.mcp.stdout.query",
			`{"structuredContent":{"rows":[[null]]}}`, `{"structuredContent":{"rows":[[null]],"extra":1}}`, ""},
		{"lost CLI capability", "$.capabilities.stdout.cli",
			`{"commands":["report deliver"]}`, `{"commands":["report run"]}`, ".commands[0]"},
		{"changed task cap", "$.tasks.stdout",
			`{"grants":[{"max_rows":2}]}`, `{"grants":[{"max_rows":3}]}`, ".grants[0].max_rows"},
		{"lost deferred verification", "$.plan.stdout",
			`{"deferred":["manifest_verification"]}`, `{"deferred":[]}`, ".deferred[0]"},
		{"moved mask", "$.delivery.stdout",
			`{"metadata":{"masked_columns":[1]}}`, `{"metadata":{"masked_columns":[0]}}`, ".metadata.masked_columns[0]"},
		{"unmasked sample", "$.preview.stdout",
			`{"rows":[["105","[REDACTED]"]]}`, `{"rows":[["105","pending"]]}`, ".rows[0][1]"},
		{"invalid ZIP size", "$.delivery.stdout", `{"size_bytes":1005}`, `{"size_bytes":0}`, ".size_bytes"},
		{"new required tool input", "$.mcp.stdout.tools.tools[0].inputSchema",
			`{"required":["sql"]}`, `{"required":["sql","limit"]}`, ".required"},
		{"broadened connection", "$.mcp.stdout.connections.structuredContent",
			`{"connections":[{"name":"catalog","tools":["tables"]}]}`,
			`{"connections":[{"name":"catalog","tools":["tables","query"]}]}`, ".connections[0].tools"},
		{"MCP positional null", "$.mcp.stdout.query.structuredContent",
			`{"rows":[["101",null,""]]}`, `{"rows":[["101","",null]]}`, ".rows[0][1]"},
		{"MCP partial result", "$.mcp.stdout.query.structuredContent",
			`{"truncated":true}`, `{"truncated":false}`, ".truncated"},
		{"MCP denial code", "$.mcp.stdout.denial",
			`{"_meta":{"error":{"code":"permission_denied"}}}`, `{"_meta":{"error":{"code":"invalid_input"}}}`, "._meta.error.code"},
		{"MCP denial flag", "$.mcp.stdout.denial", `{"isError":true}`, `{"isError":false}`, ".isError"},
		{"bad digest", "$.verify.stdout", `{"files":[{"sha256":"old"}]}`, `{"files":[{"sha256":"short"}]}`, ".files[0].sha256"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before, err := agentJSONStream([]byte(tc.before))
			if err != nil {
				t.Fatal(err)
			}
			after, err := agentJSONStream([]byte(tc.after))
			if err != nil {
				t.Fatal(err)
			}
			err = compareAgentJSON(tc.path, before, after)
			if tc.problem == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.HasPrefix(err.Error(), tc.path+tc.problem+":") {
				t.Fatalf("expected failure at %s%s, got %v", tc.path, tc.problem, err)
			}
		})
	}
}

func TestAgentJSONStream(t *testing.T) {
	for _, invalid := range []string{" ", "null", "[]", "{", "{}\n{}", "warning\n{}", "{} trailing"} {
		if _, err := agentJSONStream([]byte(invalid)); err == nil {
			t.Errorf("accepted invalid stream %q", invalid)
		}
	}
}
