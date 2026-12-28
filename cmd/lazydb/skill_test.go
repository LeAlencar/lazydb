package main

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

var skillBinary = flag.String("skill-binary", "", "installed lazydb executable to use for the skill demos")

type skillField struct{ Name string }

func requireSkillNames(t *testing.T, kind string, fields []skillField, names ...string) {
	t.Helper()
	for _, name := range names {
		if !slices.Contains(fields, skillField{Name: name}) {
			t.Fatalf("missing %s %s", kind, name)
		}
	}
}

// Exercise the same entry point in a child process during go test. With
// -skill-binary the same tasks run against a separately installed binary.
func TestAgentSkill(t *testing.T) {
	if args := flag.Args(); len(args) > 0 && args[0] == "lazydb" && os.Getenv("LAZYDB_SKILL_DEMO") == "demo:" {
		os.Args = args
		main()
	}
	d := skillDemo{home: t.TempDir(), binary: *skillBinary}
	if d.binary != "" {
		path, err := exec.LookPath(d.binary)
		if err != nil {
			t.Fatal(err)
		}
		d.binary, err = filepath.Abs(path)
		if err != nil {
			t.Fatal(err)
		}
	}

	d.checkHelp(t)
	var config struct{ Path string }
	if err := json.Unmarshal(d.run(t, nil, "config", "path"), &config); err != nil {
		t.Fatal(err)
	}
	if rel, err := filepath.Rel(d.home, config.Path); err != nil || !filepath.IsLocal(rel) {
		t.Fatal("config would escape the temporary home")
	}
	d.run(t, nil, "connections", "add", "reader", "--env", "LAZYDB_SKILL_DEMO")
	checkSkillJSON(t, d.run(t, nil, "connections"), `{"connections":["reader"]}`)

	t.Run("bounded read and offline mask", d.read)
	t.Run("complete delivery", d.delivery)
	t.Run("lost export response", d.reconcileDelivery)
	t.Run("approved connections", d.discovery)
	t.Run("approved report", func(t *testing.T) {
		d.reports(t, filepath.Join(filepath.Dir(config.Path), "reports"))
	})
}

func (d skillDemo) checkHelp(t *testing.T) {
	t.Helper()
	brief := d.run(t, nil, "help", "--brief")
	var index struct {
		Commands   []skillField
		ScopedHelp string `json:"scoped_help"`
	}
	if json.Unmarshal(brief, &index) != nil || index.ScopedHelp != "lazydb help COMMAND [SUBCOMMAND] --json" {
		t.Fatal("invalid compact command index")
	}
	requireSkillNames(t, "command", index.Commands, "config path", "connections add", "connections", "ping", "describe", "mcp")
	for _, op := range []struct {
		path  string
		flags []string
	}{
		{"query", []string{"demo", "limit"}},
		{"render", []string{"mask", "csv", "require-complete"}},
		{"report", []string{"demo", "mask", "csv", "manifest", "require-complete", "keep-receipts"}},
		{"report verify", []string{"require-mask"}},
		{"report bundle", []string{"receipt", "include", "zip"}},
		{"receipts list", []string{"json"}},
	} {
		requireSkillNames(t, "command", index.Commands, op.path)
		data := d.run(t, nil, append([]string{"help"}, strings.Fields(op.path)...)...)
		t.Logf("help %s stdout bytes=%d", op.path, len(data))
		var doc struct {
			Path  string
			Forms []struct{ Flags map[string]json.RawMessage }
		}
		if json.Unmarshal(data, &doc) != nil || doc.Path != op.path || len(doc.Forms) != 1 {
			t.Fatalf("invalid scoped help for %s", op.path)
		}
		for _, flag := range op.flags {
			if doc.Forms[0].Flags[flag] == nil {
				t.Fatalf("missing %s flag --%s", op.path, flag)
			}
		}
	}

	// Compare the fallback's stdout size independently of any model usage.
	full := d.run(t, nil, "--help")
	t.Logf("help stdout bytes brief=%d full=%d", len(brief), len(full))
	if len(brief) >= len(full) {
		t.Fatal("expected a smaller command index than the full guide")
	}
	var guide struct {
		Commands      []skillField
		Flags         map[string]json.RawMessage
		QueryReadOnly bool `json:"query_read_only"`
		Render        struct{ Offline bool }
		MCP           struct {
			Tools []string `json:"opt_in_report_tools"`
		}
	}
	if err := json.Unmarshal(full, &guide); err != nil {
		t.Fatal(err)
	}
	requireSkillNames(t, "command", guide.Commands, "config path", "connections add", "connections",
		"ping", "describe", "query", "render", "mcp", "report", "report verify", "report bundle", "receipts list")
	for _, name := range []string{"json", "env", "conn", "limit", "mask", "policy", "discovery",
		"csv", "require-complete", "manifest", "require-mask", "receipt", "include", "zip", "keep-receipts"} {
		if guide.Flags[name] == nil {
			t.Fatalf("missing flag --%s", name)
		}
	}
	if !guide.QueryReadOnly || !guide.Render.Offline {
		t.Fatal("requires read-only query and offline render")
	}
	for _, tool := range []string{"list_reports", "describe_report", "run_report"} {
		if !slices.Contains(guide.MCP.Tools, tool) {
			t.Fatalf("missing MCP capability %s", tool)
		}
	}
}

type skillDemo struct {
	home, binary string
}

func (d skillDemo) command(ctx context.Context, args ...string) *exec.Cmd {
	binary := d.binary
	if binary == "" {
		binary = os.Args[0]
		args = append([]string{"-test.run=^TestAgentSkill$", "--", "lazydb"}, args...)
	}
	cmd := exec.CommandContext(ctx, binary, args...)
	cmd.Dir = d.home
	cmd.Env = []string{"HOME=" + d.home, "XDG_CONFIG_HOME=" + d.home, "APPDATA=" + d.home,
		"USERPROFILE=" + d.home, "LAZYDB_SKILL_DEMO=demo:", "GORACE=atexit_sleep_ms=0",
		"GOMAXPROCS=" + os.Getenv("GOMAXPROCS")}
	return cmd
}

func (d skillDemo) run(t *testing.T, input []byte, args ...string) []byte {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	cmd := d.command(ctx, append(args, "--json")...)
	cmd.Stdin = bytes.NewReader(input)
	out, err := cmd.Output()
	if err != nil || !json.Valid(out) {
		t.Fatalf("%s failed or returned invalid JSON (%v)", args[0], err)
	}
	return out
}

// Compare decoded objects without putting rows or raw diagnostics in test logs.
func checkSkillJSON(t *testing.T, data []byte, want string) {
	t.Helper()
	var got, expected any
	if json.Unmarshal(data, &got) != nil || json.Unmarshal([]byte(want), &expected) != nil || !reflect.DeepEqual(got, expected) {
		t.Fatal("unexpected JSON result")
	}
}

func (d skillDemo) read(t *testing.T) {
	var ping struct {
		OK             bool
		Driver, Schema string
	}
	if json.Unmarshal(d.run(t, nil, "--conn", "reader", "ping"), &ping) != nil || !ping.OK || ping.Driver != "sqlite" || ping.Schema != "main" {
		t.Fatal("expected the demo profile")
	}
	var desc struct{ Columns []skillField }
	if json.Unmarshal(d.run(t, nil, "--conn", "reader", "describe", ping.Schema, "orders"), &desc) != nil {
		t.Fatal("invalid catalog")
	}
	requireSkillNames(t, "column", desc.Columns, "id", "status")

	// Correct a known usage error once, using only the structured diagnostic.
	sql := []byte("SELECT id AS item, status AS item, NULL AS note FROM orders ORDER BY id")
	cmd := d.command(t.Context(), "--conn", "reader", "query", "--limit", "0", "--json")
	cmd.Stdin = bytes.NewReader(sql)
	out, err := cmd.Output()
	exit, ok := err.(*exec.ExitError)
	var failure struct{ Error struct{ Code, Action string } }
	if !ok || exit.ExitCode() != 2 || len(out) != 0 || json.Unmarshal(exit.Stderr, &failure) != nil ||
		failure.Error.Code != "invalid_input" || failure.Error.Action != "correct_input" {
		t.Fatal("expected a correctable limit error on stderr")
	}
	rows := d.run(t, sql, "--conn", "reader", "query", "--limit", "2")
	checkSkillJSON(t, rows, `{"columns":["item","item","note"],"row_count":2,"truncated":true,
		"rows":[["101","paid",null],["102","paid",null]]}`)
	masked := d.run(t, rows, "render", "--mask", "item", "--limit", "2")
	checkSkillJSON(t, masked, `{"columns":["item","item","note"],"row_count":2,"truncated":true,
		"rows":[["[REDACTED]","[REDACTED]",null],["[REDACTED]","[REDACTED]",null]]}`)
}

func (d skillDemo) discovery(t *testing.T) {
	for _, profile := range []string{"inventory_reader", "sales_reader"} {
		d.run(t, nil, "connections", "add", profile, "--env", "LAZYDB_SKILL_DEMO")
	}
	path, err := filepath.Abs("../../docs/mcp-discovery.example.toml")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	client := mcp.NewClient(&mcp.Implementation{Name: "skill-demo", Version: "1"}, nil)
	cmd := d.command(ctx, "mcp", "--discovery", path)
	session, err := client.Connect(ctx, &mcp.CommandTransport{Command: cmd}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	for _, tc := range []struct {
		tool string
		args map[string]string
		want string
	}{
		{"list_connections", nil, `{"connections":[{"name":"catalog","tools":["describe","tables"]},{"name":"sales","tools":["query"]}]}`},
		{"tables", map[string]string{"connection": "catalog"}, `{"tables":[{"schema":"main","name":"pending_orders","is_view":true}],"truncated":false}`},
		{"query", map[string]string{"connection": "sales", "sql": "SELECT id FROM orders ORDER BY id"}, `{"columns":["id"],"rows":[["101"],["102"]],"row_count":2,"truncated":true}`},
	} {
		res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: tc.tool, Arguments: tc.args})
		if err != nil || res.IsError {
			t.Fatalf("%s failed", tc.tool)
		}
		data, err := json.Marshal(res.StructuredContent)
		if err != nil {
			t.Fatal(err)
		}
		checkSkillJSON(t, data, tc.want)
	}
}

func (d skillDemo) reports(t *testing.T, templates string) {
	if err := os.Mkdir(templates, 0700); err != nil {
		t.Fatal(err)
	}
	const sql = "SELECT id, customer_id FROM orders WHERE status = {{status:text}} ORDER BY id"
	if err := os.WriteFile(filepath.Join(templates, "orders.sql"), []byte(sql), 0600); err != nil {
		t.Fatal(err)
	}

	for _, grant := range []bool{false, true} {
		t.Run(fmt.Sprintf("run_report=%t", grant), func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "output")
			if err := os.Mkdir(dir, 0700); err != nil {
				t.Fatal(err)
			}
			policy := "profile='reader'\nmode='reports-only'\nreports=['orders']\n"
			if grant {
				policy += fmt.Sprintf(`tools=["list_reports","describe_report","run_report"]
[output]
directory=%q
formats=["csv"]
max_rows=1
max_bytes=1048576
[[output.masks]]
report="orders"
columns=["customer_id"]
`, dir)
			} else {
				policy += "tools=['list_reports','describe_report']\n"
			}
			path := filepath.Join(filepath.Dir(dir), "policy.toml")
			if err := os.WriteFile(path, []byte(policy), 0600); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			result := shipmentReport(t, ctx, d.command(ctx, "mcp", "--policy", path))
			files, err := os.ReadDir(dir)
			if err != nil {
				t.Fatal(err)
			}
			if !grant {
				if result != nil || len(files) != 0 {
					t.Fatal("missing grant must stop without an export")
				}
				return
			}
			if len(files) != 1 || filepath.Ext(files[0].Name()) != ".csv" {
				t.Fatal("expected one CSV")
			}
			checkSkillJSON(t, result, fmt.Sprintf(`{"files":[%q],"row_count":1,"truncated":true,
				"metadata":{"scope":"query_result","completeness":"incomplete","limit":1,
				"max_bytes":1048576,"output_truncated":true,"masked_columns":[1]}}`, files[0].Name()))
			// Only the fixture operator can verify the actual masked file.
			data, err := os.ReadFile(filepath.Join(dir, files[0].Name()))
			if err != nil {
				t.Fatal(err)
			}
			records, err := csv.NewReader(bytes.NewReader(data)).ReadAll()
			if err != nil || !reflect.DeepEqual(records, [][]string{{"id", "customer_id"}, {"103", "[REDACTED]"}}) {
				t.Fatal("wrong report rows or missing mask")
			}
		})
	}
}

// The client knows neither the policy nor the output directory. Discover
// grants on each connection, even if the executable advertises run_report.
func shipmentReport(t *testing.T, ctx context.Context, cmd *exec.Cmd) []byte {
	t.Helper()
	client := mcp.NewClient(&mcp.Implementation{Name: "skill-demo", Version: "1"}, nil)
	session, err := client.Connect(ctx, &mcp.CommandTransport{Command: cmd}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	tools := make(map[string]bool)
	for tool, err := range session.Tools(ctx, nil) {
		if err != nil {
			t.Fatal(err)
		}
		if tool.InputSchema == nil {
			t.Fatal("missing tool input schema")
		}
		tools[tool.Name] = true
	}
	call := func(name string, args map[string]any) []byte {
		t.Helper()
		if !tools[name] {
			t.Fatalf("missing %s tool", name)
		}
		res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil || res.IsError {
			t.Fatalf("%s failed", name)
		}
		data, err := json.Marshal(res.StructuredContent)
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Content) != 1 {
			t.Fatalf("unexpected content for %s", name)
		}
		text, ok := res.Content[0].(*mcp.TextContent)
		if !ok {
			t.Fatalf("missing JSON text for %s", name)
		}
		checkSkillJSON(t, []byte(text.Text), string(data))
		return data
	}
	checkSkillJSON(t, call("list_reports", map[string]any{}), `{"reports":["orders"]}`)
	checkSkillJSON(t, call("describe_report", map[string]any{"name": "orders"}),
		`{"name":"orders","parameters":[{"name":"status","type":"text","required":true}]}`)
	if !tools["run_report"] {
		return nil
	}
	return call("run_report", map[string]any{"name": "orders", "params": []string{"status=shipped"}})
}
