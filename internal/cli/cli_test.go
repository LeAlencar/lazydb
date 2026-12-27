package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
)

func run(t *testing.T, input string, wantCode int, args ...string) (string, string) {
	t.Helper()
	var out, stderr bytes.Buffer
	code := Run(t.Context(), "test", args, strings.NewReader(input), &out, &stderr)
	if code != wantCode || (code != 0 && out.Len() != 0) || (code == 0 && stderr.Len() != 0) {
		t.Fatalf("%v: status %d, stdout %q, stderr %q", args, code, out.String(), stderr.String())
	}
	return out.String(), stderr.String()
}

func TestOfflineCLI(t *testing.T) {
	t.Setenv("LAZYDB_DSN", "invalid")
	out, _ := run(t, "", 0, "--help", "--json")
	var guide struct {
		Commands []command
		Flags    map[string]any
		ReadOnly bool `json:"query_read_only"`
	}
	if err := json.Unmarshal([]byte(out), &guide); err != nil || len(guide.Commands) != len(commands) || !guide.ReadOnly || guide.Flags["limit"] == nil {
		t.Fatalf("invalid guide %v, %s", err, out)
	}
	out, _ = run(t, "", 0, "--version")
	if out != "lazydb test\n" {
		t.Fatal(out)
	}
	sql := "SELECT 'São Paulo'\nFROM customers"
	file := filepath.Join(t.TempDir(), "file.sql")
	if err := os.WriteFile(file, []byte(sql), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"sql", "-f", file}, {"sql"}, {"sql", sql}} {
		out, _ = run(t, sql, 0, args...)
		if out != "1 │ SELECT 'São Paulo'\n2 │ FROM customers\n" {
			t.Fatal(out)
		}
	}
}

func TestConnectionNamesOnly(t *testing.T) {
	for _, env := range []string{"XDG_CONFIG_HOME", "APPDATA", "HOME"} {
		t.Setenv(env, t.TempDir())
	}
	cfg := &config.Config{}
	cfg.AddConnection(config.Connection{Name: "local", Host: "private", Password: "secret"})
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	out, _ := run(t, "", 0, "connections")
	if out != "{\"connections\":[\"local\"]}\n" {
		t.Fatal(out)
	}
	_, msg := run(t, "", 2, "tables", "--conn", "missing")
	if !json.Valid([]byte(msg)) || strings.Contains(msg, "secret") {
		t.Fatal(msg)
	}
}

func TestMachineErrors(t *testing.T) {
	t.Setenv("LAZYDB_DSN", "")
	for _, args := range [][]string{
		{"query"}, {"query", "--limit", "0", "SELECT 1"}, {"query", "a", "b"}, {"describe"},
		{"tables", "--conn", "test", "--dsn", "bad"}, {"unknown"}, {"query", "SELECT 1"},
		{"sql", "--json", "--file", "x", "SELECT 1"}, {"query", "--timeout", "0", "SELECT 1"},
	} {
		_, msg := run(t, "", 2, args...)
		if !json.Valid([]byte(msg)) || !strings.Contains(msg, "\"message\"") {
			t.Errorf("%v: %s", args, msg)
		}
	}
	_, msg := run(t, "", 1, "schemas", "--dsn", "postgres://user:never_print@host:badport/db")
	if !json.Valid([]byte(msg)) || strings.Contains(msg, "never_print") {
		t.Fatal(msg)
	}
}

func TestHumanRowCounts(t *testing.T) {
	isolatedCLI(t)
	const sql = "SELECT id FROM orders ORDER BY id"
	out, _ := run(t, sql, 0, "--demo", "query", "--limit", "1", "--format", "table")
	if !strings.Contains(out, "1 row shown · truncated") {
		t.Fatal(out)
	}
	for _, tc := range []struct{ query, want string }{
		{"SELECT 1 WHERE 0", "0 rows · complete"},
		{"SELECT 1", "1 row · complete"},
		{sql, "1 row · truncated by --limit"},
	} {
		path := filepath.Join(t.TempDir(), "one.csv")
		out, _ := run(t, tc.query, 0, "--demo", "report", "--csv", path, "--limit", "1", "--format", "table")
		if !strings.HasPrefix(out, tc.want+"\n") {
			t.Fatal(out)
		}
	}
}

func TestResultFormats(t *testing.T) {
	r := &db.QueryResult{Columns: []string{"a", "a", "b", "c"}, Rows: [][]string{{"", "NULL", "", "a,\nβ"}}, Nulls: [][]bool{{true, false, false, false}}, Truncated: true}
	var out, stderr bytes.Buffer
	p := printer{out: &out, err: &stderr, machine: true}
	if err := p.query("SELECT", r, 0); err != nil {
		t.Fatal(err)
	}
	if got, want := out.String(), "{\"columns\":[\"a\",\"a\",\"b\",\"c\"],\"row_count\":1,\"rows\":[[null,\"NULL\",\"\",\"a,\\nβ\"]],\"truncated\":true}\n"; got != want {
		t.Fatalf("got %q", got)
	}
	out.Reset()
	p.csv, p.machine = true, false
	if err := p.query("SELECT", r, 0); err != nil {
		t.Fatal(err)
	}
	if out.String() != "a,a,b,c\n,NULL,,\"a,\nβ\"\n" || !strings.Contains(stderr.String(), "truncated") {
		t.Fatalf("CSV %q, warning %s", out.String(), stderr.String())
	}
}

func TestCLIWithPostgres(t *testing.T) {
	dsn := os.Getenv("LAZYDB_TEST_DSN")
	if dsn == "" {
		t.Skip("set LAZYDB_TEST_DSN to run PostgreSQL tests")
	}
	t.Setenv("LAZYDB_DSN", dsn)
	out, _ := run(t, "select generate_series(1, 4) as i", 0, "query", "--limit", "2")
	if !strings.Contains(out, `"rows":[["1"],["2"]],"truncated":true`) {
		t.Fatal(out)
	}
	out, _ = run(t, "", 0, "query", "select 1 as id where false", "--json")
	if !strings.Contains(out, `"rows":[]`) {
		t.Fatal(out)
	}
	_, msg := run(t, "", 1, "query", "select 1/0", "--json")
	if !strings.Contains(msg, `"sqlstate":"22012"`) {
		t.Fatal(msg)
	}
	for _, args := range [][]string{{"schemas"}, {"databases"}, {"tables"}, {"describe", "pg_catalog", "pg_class"}} {
		out, _ = run(t, "", 0, args...)
		if !json.Valid([]byte(out)) {
			t.Errorf("%v: %s", args, out)
		}
	}
}

func TestConfigCommands(t *testing.T) {
	for _, env := range []string{"HOME", "APPDATA", "XDG_CONFIG_HOME"} {
		t.Setenv(env, t.TempDir())
	}
	t.Setenv("LAZYDB_DSN", "invalid")
	path, err := config.Path()
	if err != nil {
		t.Fatal(err)
	}
	out, _ := run(t, "", 0, "config", "path", "--format", "table")
	if strings.TrimSpace(out) != path {
		t.Fatal(out)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("config path created a file")
	}
	cfg := &config.Config{Appearance: config.Appearance{Theme: "terminal"}, Connections: []config.Connection{{Password: "secret"}}}
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	out, _ = run(t, "", 0, "config", "check", "--json")
	if out != "{\"valid\":true}\n" {
		t.Fatal(out)
	}
	cfg.Appearance.Colors = map[string]string{"accent": "secret"}
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	_, msg := run(t, "", 2, "config", "check", "--json")
	if strings.Contains(msg, "secret") || !strings.Contains(msg, "appearance.colors.accent") {
		t.Fatal(msg)
	}
	run(t, "", 0, "--demo", "query", "SELECT 1", "--json")
	run(t, "", 2, "config", "check", "--demo")
	run(t, "", 2, "config", "edit")
}

func TestAgentEntrypoints(t *testing.T) {
	t.Setenv("LAZYDB_DSN", "")
	out, _ := run(t, "", 0, "context", "main", "--demo", "--limit", "1")
	var view struct {
		Tables    []struct{ Table string }
		Total     int `json:"total_tables"`
		Truncated bool
	}
	if err := json.Unmarshal([]byte(out), &view); err != nil || len(view.Tables) != 1 || view.Total != 3 || !view.Truncated || strings.Contains(out, "Marina") {
		t.Fatal(out, err)
	}
	out, _ = run(t, "", 0, "join", "orders", "customers", "--demo", "--json")
	var joins struct{ Paths []struct{ SQL string } }
	if err := json.Unmarshal([]byte(out), &joins); err != nil || len(joins.Paths) != 1 {
		t.Fatal(out, err)
	}
	out, _ = run(t, joins.Paths[0].SQL, 0, "--demo", "query", "--limit", "1")
	if !strings.Contains(out, `"row_count":1`) || !strings.Contains(out, `"truncated":true`) {
		t.Fatal(out)
	}
	out, _ = run(t, "", 0, "--demo", "join", "main", "orders", "customers", "--format", "table")
	if !strings.Contains(out, `JOIN "main"."customers"`) {
		t.Fatal(out)
	}
	for _, shell := range []string{"bash", "zsh", "fish"} {
		out, _ := run(t, "", 0, "completion", shell)
		if !strings.Contains(out, "lazydb") || !strings.Contains(out, "--") || json.Valid([]byte(out)) {
			t.Fatalf("invalid completion for %s", shell)
		}
	}
	if out, _ := run(t, "", 0, "mcp", "--demo"); out != "" {
		t.Fatal("unexpected protocol output")
	}
	_, msg := run(t, "", 1, "mcp", "--dsn", "postgres://fake:do_not_emit@invalid:badport/db")
	if strings.Contains(msg, "do_not_emit") || !strings.Contains(msg, "cannot open MCP database target") {
		t.Fatal(msg)
	}
	for _, args := range [][]string{{"mcp"}, {"--demo", "mcp", "--json"}, {"--demo", "completion", "bash"}, {"completion", "elvish"}, {"completion", "fish", "--json"}, {"join", "orders"}, {"context", "foo", "bar"}, {"context", "--limit", "0"}, {"join", "orders", "customers", "--limit", "1"}, {"query", "--demo", "--production", "SELECT 1"}} {
		run(t, "", 2, args...)
	}
}

func TestProductionProfileFlag(t *testing.T) {
	for _, name := range []string{"HOME", "XDG_CONFIG_HOME", "APPDATA"} {
		t.Setenv(name, t.TempDir())
	}
	t.Setenv("LAZYDB_FIXTURE_URL", db.DemoDSN)
	run(t, "", 0, "connections", "add", "customer-db", "--production", "--env", "LAZYDB_FIXTURE_URL")
	cfg, err := config.Load()
	if err != nil || len(cfg.Connections) != 1 || !cfg.Connections[0].Production {
		t.Fatalf("missing production flag: %v", err)
	}
	run(t, "", 1, "--conn", "customer-db", "query", "DELETE FROM orders")
	cfg.Keybindings = map[string]string{"sort": "f"}
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	_, msg := run(t, "", 2, "config", "check", "--json")
	if !strings.Contains(msg, "conflicts") {
		t.Fatal(msg)
	}
}

func TestRenderOffline(t *testing.T) {
	isolatedCLI(t)
	t.Setenv("LAZYDB_DSN", "invalid://must-not-connect")
	path, err := config.Path()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("invalid config"), 0600); err != nil {
		t.Fatal(err)
	}
	result, _ := run(t, "", 0, "--demo", "query", "SELECT 42 AS n, NULL AS n, '' AS e, 'NULL' AS v FROM orders", "--limit", "2", "--json")
	out, _ := run(t, result, 0, "render", "--json")
	if out != result {
		t.Fatal(out, result)
	}
	out, _ = run(t, `[{"city":"São Paulo","id":1},{"id":2,"city":"Belém"}]`, 0, "render", "--format", "table", "--limit", "1")
	if !strings.Contains(out, "São Paulo") || !strings.Contains(out, "truncated") || strings.Contains(out, "Belém") || strings.Contains(out, "0s") {
		t.Fatal(out)
	}
	out, _ = run(t, `[{"name":"a\u001b[31m\nn"}]`, 0, "render", "--format", "table")
	if strings.Contains(out, "\x1b") || !strings.Contains(out, "␛[31m↵n") {
		t.Fatal(out)
	}
	out, _ = run(t, "", 0, "--help", "--json")
	if !strings.Contains(out, `"offline":true`) || !strings.Contains(out, `"name":"render"`) {
		t.Fatal(out)
	}
}

func TestRenderFiles(t *testing.T) {
	dir := t.TempDir()
	input, html, csv := filepath.Join(dir, "input.json"), filepath.Join(dir, "r.html"), filepath.Join(dir, "r.csv")
	if err := os.WriteFile(input, []byte(`{"rows":[[null,"","<city>"]],"columns":["a","a","b"],"truncated":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	out, _ := run(t, "", 0, "render", "-f", input, "--csv", csv, "--html", html, "--title", "A & B", "--json")
	if !strings.Contains(out, `"truncated":true`) || !strings.Contains(out, `"row_count":1`) || strings.Contains(out, "city") {
		t.Fatal(out)
	}
	h, err := os.ReadFile(html)
	if err != nil || !bytes.Contains(h, []byte("Truncated.")) || !bytes.Contains(h, []byte("A &amp; B")) || !bytes.Contains(h, []byte("&lt;city&gt;")) {
		t.Fatal(err, string(h))
	}
	c, err := os.ReadFile(csv)
	if err != nil || string(c) != "\"a\",\"a\",\"b\"\n\\N,\"\",\"<city>\"\n" {
		t.Fatal(err, string(c))
	}
	run(t, "", 1, "render", "--file", input, "--csv", csv, "--json")
	out, _ = run(t, "col,n\n\"a,b\",007\n", 0, "render", "--input", "csv", "--json")
	if !strings.Contains(out, `"rows":[["a,b","007"]]`) {
		t.Fatal(out)
	}
	out, _ = run(t, `{"columns":["name"],"rows":[]}`, 0, "render", "--json")
	if !strings.Contains(out, `"rows":[]`) {
		t.Fatal(out)
	}
}

func TestRenderRejectsInvalidInput(t *testing.T) {
	newFile := filepath.Join(t.TempDir(), "new.csv")
	for _, args := range [][]string{{"--demo"}, {"--dsn", "sqlite:foo"}, {"--conn", "bad"}, {"--sqlite", "bad"}, {"sql"}, {"--timeout", "3s"}, {"--input", "other"}, {"--limit", "0"}, {"--csv", ""}, {"--title", "x"}} {
		run(t, `[{"x":1}]`, 2, append([]string{"render", "--json"}, args...)...)
	}
	_, msg := run(t, "{\"id\":1}\n{\"private\":2}", 2, "render", "--input", "jsonl", "--json", "--limit", "1", "--csv", newFile)
	if !json.Valid([]byte(msg)) || strings.Contains(msg, "private") {
		t.Fatal(msg)
	}
	if _, err := os.Stat(newFile); !os.IsNotExist(err) {
		t.Fatal("invalid input wrote a file")
	}
	run(t, "", 2, "query", "--input", "csv", "--json")
}
