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
