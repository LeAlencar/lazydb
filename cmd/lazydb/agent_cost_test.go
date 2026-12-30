package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/lealencar/lazydb/internal/catalog"
	"github.com/lealencar/lazydb/internal/export"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

var agentCostFile = flag.String("agent-cost", "", "write the offline agent cost summary to a new JSON file")

type agentCost struct {
	Calls int `json:"calls"`
	Bytes int `json:"bytes"`
}

type costJourney struct {
	Interface string               `json:"interface"`
	Stages    map[string]agentCost `json:"stages"`
	Total     agentCost            `json:"total"`
}

type costSummary struct {
	SchemaVersion    int                     `json:"schema_version"`
	ReferenceVersion string                  `json:"reference_version"`
	Version          string                  `json:"version"`
	Journeys         map[string]*costJourney `json:"journeys"`
}

// Only account for the representation actually read by the fixture client.
// Never put SQL, paths, diagnostics, rows or receipts in a measurement.
func (j *costJourney) read(t *testing.T, stage string, data []byte) []byte {
	t.Helper()
	if len(data) == 0 || !utf8.Valid(data) {
		t.Fatalf("%s: expected nonempty UTF-8", stage)
	}
	m := j.Stages[stage]
	m.Calls++
	m.Bytes += len(data)
	j.Stages[stage] = m
	j.Total.Calls++
	j.Total.Bytes += len(data)
	return data
}

func TestAgentCost(t *testing.T) {
	d := skillDemo{binary: *skillBinary}
	if d.binary != "" && !filepath.IsAbs(d.binary) {
		t.Fatal("use an absolute -skill-binary path for cost measurements")
	}
	data := measureAgentCost(t, d)
	if !bytes.Equal(data, measureAgentCost(t, d)) {
		t.Fatal("two fresh replays produced different summaries")
	}
	if *agentCostFile == "" {
		return
	}
	f, err := os.OpenFile(*agentCostFile, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.Write(data)
	if err := errors.Join(err, f.Close()); err != nil {
		t.Fatal(err)
	}
}

func measureAgentCost(t *testing.T, d skillDemo) []byte {
	s := costSummary{SchemaVersion: 1, ReferenceVersion: "v0.8.0", Journeys: map[string]*costJourney{}}
	start := func(task, channel string) *costJourney {
		d.home = t.TempDir()
		j := &costJourney{Interface: channel, Stages: map[string]agentCost{}}
		s.Journeys[task] = j
		return j
	}

	schema := start("schema", "cli")
	s.Version = schema.guidance(t, d, "ping", "tables", "describe")
	ping := schema.read(t, "result", d.run(t, nil, "--demo", "ping"))
	checkSkillJSON(t, ping, `{"ok":true,"database":"demo","driver":"sqlite","schema":"main"}`)
	tables := schema.read(t, "result", d.run(t, nil, "--demo", "tables", "main"))
	checkSkillJSON(t, tables, `{"tables":[{"schema":"main","name":"customers","is_view":false},
		{"schema":"main","name":"orders","is_view":false},{"schema":"main","name":"pending_orders","is_view":true}]}`)
	var desc struct{ Columns []skillField }
	if json.Unmarshal(schema.read(t, "result", d.run(t, nil, "--demo", "describe", "main", "orders")), &desc) != nil {
		t.Fatal("invalid description")
	}
	requireSkillNames(t, "column", desc.Columns, "id", "customer_id")

	join := start("join", "mcp")
	path := join.tool(t, d, "join", map[string]string{"from": "orders", "to": "customers"})
	var paths catalog.JoinResult
	if json.Unmarshal(path, &paths) != nil || paths.Ambiguous || paths.Truncated ||
		len(paths.Paths) != 1 || len(paths.Paths[0].Steps) != 1 {
		t.Fatal("expected one unambiguous, complete path")
	}
	key := paths.Paths[0].Steps[0]
	if key.From.String() != "main.orders" || key.To.String() != "main.customers" ||
		!slices.Equal(key.Columns, []string{"customer_id"}) || !slices.Equal(key.Targets, key.Columns) {
		t.Fatal("unexpected join key")
	}

	preview := start("preview", "mcp")
	const sql = "SELECT city FROM customers ORDER BY customer_id"
	rows := preview.tool(t, d, "query", map[string]any{"sql": sql, "limit": 2})
	checkSkillJSON(t, rows, `{"columns":["city"],"rows":[["São Paulo"],["Belém"]],"row_count":2,"truncated":true}`)

	delivery := start("delivery", "cli")
	delivery.guidance(t, d, "report", "report verify")
	if err := os.Mkdir(filepath.Join(d.home, "out"), 0700); err != nil {
		t.Fatal(err)
	}
	const manifest = "out/manifest.json"
	receipt := delivery.read(t, "result", d.run(t, []byte(skillCustomerSQL), "--demo", "report",
		"--mask", "name", "--require-complete", "--csv", "out/data.csv", "--manifest", manifest))
	checkSkillJSON(t, receipt, `{"files":["out/data.csv"],"manifest":"out/manifest.json","row_count":5,"truncated":false,
		"metadata":{"scope":"query_result","completeness":"complete","limit":0,"output_truncated":false,"masked_columns":[0]}}`)
	check := delivery.read(t, "verification", d.run(t, nil, "report", "verify", manifest, "--require-mask", "0"))
	var verified export.Verification
	if json.Unmarshal(check, &verified) != nil || !verified.OK || !verified.Observed.OK {
		t.Fatal("masked delivery did not verify")
	}
	d.checkMaskedCustomers(t, "out/data.csv")

	recovery := start("recovery", "cli")
	recovery.guidance(t, d, "query")
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	cmd := d.command(ctx, "--demo", "query", "--limit", "0", "--json")
	cmd.Stdin = strings.NewReader(sql)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	exit, ok := err.(*exec.ExitError)
	if !ok || exit.ExitCode() != 2 || len(out) != 0 {
		t.Fatal("expected a usage error only on stderr")
	}
	var failure struct{ Error struct{ Code, Action string } }
	if json.Unmarshal(recovery.read(t, "error", stderr.Bytes()), &failure) != nil ||
		failure.Error.Code != "invalid_input" || failure.Error.Action != "correct_input" {
		t.Fatal("expected a correctable limit error")
	}
	retry := recovery.read(t, "retry", d.run(t, []byte(sql), "--demo", "query", "--limit", "2"))
	checkSkillJSON(t, retry, string(rows))

	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return append(data, '\n')
}

// These journeys require a unique exact name. Never guess between the two
// diff forms or substitute another subcommand when a capability is missing.
func uniqueCostOperation(names []skillField, want string) bool {
	op := skillField{Name: want}
	i := slices.Index(names, op)
	return i >= 0 && !slices.Contains(names[i+1:], op)
}

func (j *costJourney) guidance(t *testing.T, d skillDemo, names ...string) string {
	t.Helper()
	var index struct {
		Version  string
		Commands []skillField
	}
	if json.Unmarshal(j.read(t, "index", d.run(t, nil, "help", "--brief")), &index) != nil || index.Version == "" {
		t.Fatal("invalid compact index")
	}
	for _, name := range names {
		if !uniqueCostOperation(index.Commands, name) {
			t.Fatalf("missing or ambiguous operation %s", name)
		}
		args := append([]string{"help"}, strings.Fields(name)...)
		var doc struct {
			Path  string
			Forms []skillField
		}
		if json.Unmarshal(j.read(t, "help", d.run(t, nil, args...)), &doc) != nil ||
			doc.Path != name || !uniqueCostOperation(doc.Forms, name) {
			t.Fatalf("missing or ambiguous scoped help for %s", name)
		}
	}
	return index.Version
}

func (j *costJourney) tool(t *testing.T, d skillDemo, name string, args any) []byte {
	t.Helper()
	session := evaluationServer(t, d, "--demo")
	defer session.Close()
	j.read(t, "instructions", []byte(session.InitializeResult().Instructions))
	list, err := session.ListTools(t.Context(), nil)
	if err != nil || list.NextCursor != "" {
		t.Fatal("expected a complete tools/list page")
	}
	data, err := json.Marshal(list)
	if err != nil {
		t.Fatal("invalid tool list")
	}
	j.read(t, "tools", data)
	var names []skillField
	for _, tool := range list.Tools {
		if tool.InputSchema == nil {
			t.Fatal("missing input schema")
		}
		names = append(names, skillField{tool.Name})
	}
	if !uniqueCostOperation(names, name) {
		t.Fatalf("missing or ambiguous tool %s", name)
	}
	result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil || result.IsError || len(result.Content) != 1 {
		t.Fatalf("%s failed", name)
	}
	content, ok := result.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("expected JSON text from %s", name)
	}
	return j.read(t, "result", []byte(content.Text))
}

func TestAgentCostDiscovery(t *testing.T) {
	forms := []skillField{{"diff"}, {"diff"}, {"report"}, {"report verify"}}
	if uniqueCostOperation(forms, "diff") || uniqueCostOperation(forms, "report run") ||
		!uniqueCostOperation(forms, "report") || !uniqueCostOperation(forms, "report verify") {
		t.Fatal("expected exact, unambiguous command selection")
	}
}

func TestAgentCostBytes(t *testing.T) {
	j := costJourney{Stages: map[string]agentCost{}}
	j.read(t, "result", []byte("東京\n"))
	j.read(t, "result", []byte("é"))
	j.read(t, "error", []byte("{}\n"))
	if j.Stages["result"] != (agentCost{2, 9}) || j.Stages["error"] != (agentCost{1, 3}) || j.Total != (agentCost{3, 12}) {
		t.Fatal("count each call and every UTF-8 byte including newlines")
	}
}
