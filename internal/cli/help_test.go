package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/kballard/go-shellquote"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/errcode"
	"github.com/lealencar/lazydb/internal/testutil"
)

func readCommandHelp(t *testing.T, path string) commandHelp {
	t.Helper()
	out, _ := run(t, "", 0, append([]string{"help", "--json"}, strings.Fields(path)...)...)
	var doc commandHelp
	if err := json.Unmarshal([]byte(out), &doc); err != nil || doc.Version != "test" || doc.Path != path || doc.Forms == nil {
		t.Fatalf("invalid scoped help for %s: %v, %s", path, err, out)
	}
	return doc
}

// Resolve the schema that went over the wire, not an in-memory definition.
// Decode fixtures as untyped JSON to preserve nulls and catch type changes.
func checkHelpSchema(t *testing.T, s *schema, data string, valid bool) {
	t.Helper()
	if s == nil || s.Schema != schemaDraft {
		t.Fatal("missing standalone JSON schema")
	}
	resolved, err := s.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	var instance any
	if err := json.Unmarshal([]byte(data), &instance); err != nil {
		t.Fatal(err)
	}
	if err := resolved.Validate(instance); (err == nil) != valid {
		t.Fatalf("expected valid=%t, got %v for %s", valid, err, data)
	}
}

func TestBriefHelpRegistry(t *testing.T) {
	out, _ := run(t, "", 0, "help", "--brief", "--json")
	var index struct {
		SchemaVersion int    `json:"schema_version"`
		Version       string `json:"version"`
		ScopedHelp    string `json:"scoped_help"`
		Commands      []struct {
			Name        string   `json:"name"`
			ID          string   `json:"id"`
			Description string   `json:"description"`
			Aliases     []string `json:"aliases"`
		} `json:"commands"`
	}
	decoder := json.NewDecoder(strings.NewReader(out))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&index); err != nil {
		t.Fatal(err)
	}
	if index.SchemaVersion != 1 || index.Version != "test" || index.ScopedHelp != "lazydb help COMMAND [SUBCOMMAND] --json" ||
		len(index.Commands) != len(commands) {
		t.Fatal("invalid index version, scoped help syntax or command count")
	}
	for i, cmd := range commands {
		entry := index.Commands[i]
		if entry.Name != cmd.Name || entry.Description == "" || entry.Description != cmd.Description {
			t.Fatalf("index entry %d does not describe %s", i, cmd.Name)
		}
		doc := readCommandHelp(t, entry.Name)
		if !slices.ContainsFunc(doc.Forms, func(form helpForm) bool {
			return form.ID == entry.ID && form.command == cmd
		}) {
			t.Fatalf("no matching scoped form for %s, id %q", entry.Name, entry.ID)
		}
		if cmd.Name == "connections" && !slices.Equal(entry.Aliases, []string{"connections list"}) {
			t.Fatal("missing connections list alias")
		}
	}
}

func TestCommandHelpSelection(t *testing.T) {
	for path, want := range map[string][]string{
		"config": {"path", "check"}, "report": {"list", "presets", "describe", "preview", "compare", "run", "incremental", "deliver", "package", "bundle", "verify"},
		"connections": {"list", "add", "migrate", "remove", "import", "op-list", "import-op"}, "stats": {"query"}, "diff": {"query"},
	} {
		doc := readCommandHelp(t, path)
		if !slices.Equal(doc.Subcommands, want) || (len(doc.Forms) == 0) != (path == "config") {
			t.Fatalf("%s: unexpected child commands %v or form count %d", path, doc.Subcommands, len(doc.Forms))
		}
	}
	diff := readCommandHelp(t, "diff").Forms
	if len(diff) != 2 || diff[0].ID != "rows" || diff[1].ID != "schema" {
		t.Fatal("missing distinct diff forms")
	}
	rows, metadata := diff[0].Flags, diff[1].Flags
	if !rows["key"].Repeatable || !rows["key"].Required || rows["timeout"] != nil || rows["from"] != nil ||
		!metadata["from"].Required || !metadata["to"].Required || metadata["key"] != nil || metadata["input"] != nil {
		t.Fatal("diff flags crossed forms")
	}
	preview := readCommandHelp(t, "report preview").Forms[0]
	if l := preview.Flags["limit"]; l.Default != "20" || *l.Minimum != 1 || *l.Maximum != 100 ||
		len(preview.ExactlyOne) != 4 || !preview.Flags["param"].Repeatable || preview.Flags["file"] != nil || preview.Flags["csv"] != nil {
		t.Fatal("invalid preview flags or effective defaults")
	}
	report := readCommandHelp(t, "report run").Forms[0]
	if report.Flags["limit"].Default != "" || !slices.Equal(report.Flags["output-format"].Enum, reportFormats) || report.Flags["file"] != nil {
		t.Fatal("invalid report run flags")
	}
	query := readCommandHelp(t, "query").Forms[0]
	if query.Flags["file"].Shorthand != "f" || !slices.Contains(query.Flags["format"].Enum, "csv") || query.Flags["mask"] != nil {
		t.Fatal("wrong query flags")
	}
}

func TestCommandHelpExamples(t *testing.T) {
	// Every published JSON example runs as CLI arguments in an isolated
	// workspace. No shell, user profiles, keyring or network are involved.
	paths := map[string]int{"connections list": 1}
	for _, cmd := range commands {
		paths[cmd.Name]++
	}
	for path, count := range paths {
		t.Run(path, func(t *testing.T) {
			doc := readCommandHelp(t, path)
			if len(doc.Forms) != count {
				t.Fatalf("expected %d forms, got %d", count, len(doc.Forms))
			}
			for _, form := range doc.Forms {
				if form.Name != path || form.Description == "" || len(form.Outputs) == 0 || form.Example == "" {
					t.Fatal("incomplete command description")
				}
				if path == "activity" || path == "approvals" || path == "mcp" || path == "completion" || path == "watch" || path == "draft" {
					if form.Result != nil || form.Flags["json"] != nil || form.Flags["format"] != nil {
						t.Fatal("unexpected CLI JSON output")
					}
					continue
				}
				t.Run(form.ID, func(t *testing.T) {
					isolatedKeyringCLI(t)
					if path == "connections op-list" {
						fakeOPList(t)
					}
					t.Chdir(testutil.RealTempDir(t))
					prepareHelpExample(t, path)
					args, err := shellquote.Split(form.Example)
					if err != nil || args[0] != "lazydb" || !slices.Contains(args, "--json") {
						t.Fatalf("invalid example %q", form.Example)
					}
					if path == "grants revoke" {
						args[3] = createTestGrant(t).ID
					}
					var input string
					switch path {
					case "analysis save":
						input = analysisFixture
					case "analysis inspect", "analysis read", "analysis delete":
						args[3] = saveAnalysisFixture(t)
					case "open":
						args[2] = saveAnalysisFixture(t)
					}
					out, _ := run(t, input, 0, args[1:]...)
					checkHelpSchema(t, form.Result, out, true)
					checkHelpSchema(t, form.Result, "{}", false)
					for _, other := range doc.Forms {
						if other.ID != form.ID {
							checkHelpSchema(t, other.Result, out, false)
						}
					}
				})
			}
		})
	}
}

func prepareHelpExample(t *testing.T, path string) {
	t.Helper()
	write := func(name, data string) {
		t.Helper()
		if err := os.WriteFile(name, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	switch path {
	case "report verify":
		run(t, "SELECT id, customer_id FROM orders", 0, "--demo", "report", "--csv", "orders.csv", "--manifest", "delivery.json", "--mask", "customer_id")
	case "report bundle":
		receipt, _ := run(t, "SELECT id FROM orders", 0, "--demo", "report", "--csv", "orders.csv", "--html", "orders.html", "--json")
		write("orders.json", receipt)
	case "receipts trend":
		run(t, "", 0, "connections", "add", "reader", "--env", "TREND_TEST_ONLY")
	case "receipts paths":
		run(t, "SELECT 1", 0, "--demo", "report", "--csv", "sample.csv", "--keep-receipts", "1")
	case "schedule plan", "schedule enable", "schedule pause", "schedule resume", "schedule remove", "schedule run", "schedule receipts":
		prepareScheduleExample(t, path)
	case "update":
		fakeUpdate(t)
	case "mcp restrict":
		run(t, "", 0, "connections", "add", "reader", "--env", "RESTRICT_FIXTURE")
		run(t, "", 0, "clients", "add", "North", "--profile", "reader")
		write("approved.toml", "[[connections]]\nname='test'\nprofile='reader'\nmode='database-role'\ntools=['tables','query']")
		write("recipe.toml", "version=1\nmode='catalog'\ntools=['tables']\ncatalog=[{schema='main',table='orders'}]")
		if err := os.Mkdir("reviewed", 0700); err != nil {
			t.Fatal(err)
		}
	case "grants create", "grants revoke", "agent session":
		run(t, "", 0, "connections", "add", "reader", "--env", "LAZYDB_GRANT_FIXTURE")
	case "connections add":
		if err := config.Save(&config.Config{
			Connections: []config.Connection{{Name: "acme-dev", Env: "ACME_DEV_URL"}},
			Clients:     []config.Client{{Name: "acme", Profiles: []string{"acme-dev"}}},
		}); err != nil {
			t.Fatal(err)
		}
	case "connections migrate", "connections remove":
		cfg := &config.Config{}
		cfg.AddConnection(config.Connection{Name: "dev", Host: "host.invalid", Port: 5432, Database: "example", Username: "dummy", SSLMode: "verify-full"})
		if err := config.Save(cfg); err != nil {
			t.Fatal(err)
		}
	case "connections import":
		write("profiles.json", `{"version":1,"profiles":[{"name":"dev","env":"DEMO_URL"}]}`)
	case "connections import-op":
		write("selection.json", opSelectionFixture)
	case "diff":
		write("before.json", `[{"id":1,"v":null},{"id":2,"v":""}]`)
		write("after.json", `[{"id":1,"v":"NULL"},{"id":3,"v":null}]`)
		schemaFile(t, "staging", "CREATE TABLE old(id INT); CREATE TABLE t(x TEXT)")
		schemaFile(t, "production", "CREATE TABLE new(id INT); CREATE TABLE t(x INT)")
	case "diff query":
		write("items.sql", "SELECT id, qty FROM items ORDER BY id")
		schemaFile(t, "staging", "CREATE TABLE items(id INT, qty INT); INSERT INTO items VALUES(1,NULL)")
		schemaFile(t, "production", "CREATE TABLE items(id INT, qty INT); INSERT INTO items VALUES(1,3)")
	case "report package":
		write("package.json", `{"version":1,"title":"Orders","sections":[
			{"id":"count","name":"Order count","report":"count","limit":1,"metric":true},
			{"id":"details","name":"Order details","report":"details","limit":10}]}`)
		saveReportSQL(t, "count", "SELECT count(*) AS orders FROM orders WHERE total >= {{minimum:int}}")
		saveReportSQL(t, "details", "SELECT id, total FROM orders WHERE total >= {{minimum:int}} ORDER BY id")
	case "dashboard":
		write("layout.json", `{"title":"Sample","sections":[{"name":"Sales","report":"sales","limit":2}]}`)
		saveReportSQL(t, "sales", "SELECT id FROM orders")
	case "batch check":
		schemaFile(t, "north-dev", "CREATE TABLE Sales(Amount INT, Email TEXT)")
		saveBatchRequirements(t, "sales", "SELECT Email, Amount FROM Sales", batchSalesRequirements)
	case "batch report", "batch deliver":
		for _, name := range []string{"north", "south"} {
			run(t, "", 0, "connections", "add", name+"-dev", "--env", "LAZYDB_BATCH_FIXTURE")
			run(t, "", 0, "clients", "add", name, "--profile", name+"-dev")
		}
		saveReportSQL(t, "sales", "SELECT {{month:month}} AS period")
	case "report incremental":
		run(t, "", 0, "connections", "add", "reader", "--env", "WINDOW_TEST_ONLY")
		saveReportSQL(t, "orders", "SELECT id FROM orders WHERE id >= {{lower:int}} AND id < {{upper:int}} ORDER BY id")
	case "report describe", "report preview", "report run", "report deliver", "report list":
		saveReportSQL(t, "sales", "SELECT id, {{month:month}} AS period FROM orders")
	case "report compare":
		schemaFile(t, "shop", "CREATE TABLE sales(month TEXT, customer INT, sku TEXT, amount TEXT); INSERT INTO sales VALUES('2026-01',7,'A','0'), ('2026-02',7,'A','3.5')")
		saveReportSQL(t, "sales", "SELECT sku, amount FROM sales WHERE month = {{month:month}} AND customer = {{customer:int}} ORDER BY sku")
	case "render":
		write("sales.csv", "id,total\n1,10\n")
	case "workbook", "stats":
		write("sales.json", `[{"id":1,"total":null}]`)
		write("plan.toml", "[[sheets]]\nname = 'Sales'\nfile = 'sales.json'\n")
	case "sql":
		write("orders.sql", "SELECT 1")
	}
}

func TestCommandHelpVariants(t *testing.T) {
	isolatedCLI(t)
	t.Chdir(t.TempDir())
	for _, tc := range []struct {
		path, input string
		flags       []string
	}{
		{"query", "SELECT NULL AS a, '' AS a", nil},
		{"query", "SELECT id FROM orders ORDER BY id", []string{"--page", "--limit", "1"}},
		{"query", "SELECT id FROM orders WHERE 0", nil},
		{"render", `[{"id":1}]`, []string{"--csv", "data.csv"}},
		{"report run", "", []string{"sales", "--output-dir", ".", "--output-format", "html"}},
		{"stats", `[{"id":null}, {"id":2}]`, []string{"--metrics", "mean,distribution"}},
		{"context", "", nil},
		{"doctor", "", []string{"--ping", "--demo"}},
	} {
		if tc.path == "report run" {
			saveReportSQL(t, "sales", "SELECT id FROM orders")
		}
		args := append(strings.Fields(tc.path), tc.flags...)
		if tc.path == "query" || tc.path == "context" || tc.path == "report run" {
			args = append(args, "--demo")
		}
		out, _ := run(t, tc.input, 0, append(args, "--json")...)
		checkHelpSchema(t, readCommandHelp(t, tc.path).Forms[0].Result, out, true)
	}
	query := readCommandHelp(t, "query").Forms[0].Result
	for _, invalid := range []string{
		`{"columns":["a"],"rows":[[2]],"row_count":1,"truncated":false}`,
		`{"columns":[],"rows":null,"row_count":0,"truncated":false}`,
		`{"columns":["a"],"rows":[],"row_count":0,"truncated":false,"next_page_token":"x"}`,
	} {
		checkHelpSchema(t, query, invalid, false)
	}
}

func TestCommandHelpErrors(t *testing.T) {
	isolatedCLI(t)
	doc := readCommandHelp(t, "doctor")
	_, usage := run(t, "", 2, "doctor", "--ping", "--json")
	_, failure := run(t, "", 1, "doctor", "--ping", "--dsn", "invalid", "--json")
	checkHelpSchema(t, doc.ErrorSchema, usage, true)
	checkHelpSchema(t, doc.ErrorSchema, failure, true)
	checkHelpSchema(t, doc.Forms[0].Result, failure, false)

	s := readCommandHelp(t, "query").ErrorSchema
	_, msg := run(t, "SELECT * FROM absent", 1, "query", "--demo", "--json")
	checkHelpSchema(t, s, msg, true)
	checkHelpSchema(t, s, failure, false)
	var buf bytes.Buffer
	report(&buf, true, 1, &pgconn.PgError{Code: "40001", Position: 1, Message: "fixture", Hint: "try again"})
	checkHelpSchema(t, s, buf.String(), true)
	for _, code := range errcode.Codes() {
		buf.Reset()
		report(&buf, true, 1, code.New("fixture"))
		checkHelpSchema(t, s, buf.String(), true)
	}
	checkHelpSchema(t, s, `{"error":{"code":"busy","action":"stop","message":"fixture"}}`, false)
	checkHelpSchema(t, s, `{"error":{"code":"invalid_input","action":"correct_input","message":"fixture","retryable":true}}`, false)
}
