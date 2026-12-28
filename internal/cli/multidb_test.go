package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
)

func isolatedCLI(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	for _, env := range []string{"XDG_CONFIG_HOME", "APPDATA", "HOME", "USERPROFILE"} {
		t.Setenv(env, dir)
	}
	// Explicit targets must take precedence over the fallback URL.
	t.Setenv("LAZYDB_DSN", "invalid")
}

func TestDriverDiscovery(t *testing.T) {
	isolatedCLI(t)
	for _, cmd := range []string{"drivers", "--help"} {
		out, _ := run(t, "", 0, cmd, "--json")
		var result struct{ Drivers []config.Engine }
		if err := json.Unmarshal([]byte(out), &result); err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, driver := range result.Drivers {
			if driver.Name == "" || driver.ReadQuery == "" || !strings.HasPrefix(driver.Example, driver.ID+":") {
				t.Errorf("incomplete %s entry for %s", cmd, driver.ID)
			}
			names = append(names, driver.ID)
		}
		for _, id := range []string{"postgres", "mysql", "mariadb", "sqlite", "sqlserver", "oracle", "cockroachdb"} {
			if !slices.Contains(names, id) {
				t.Errorf("%s omitted %s", cmd, id)
			}
		}
	}
}

func TestDemoCLI(t *testing.T) {
	isolatedCLI(t)
	checkPing(t, "sqlite", "--demo")
	out, _ := run(t, "", 0, "--demo", "schemas", "--json")
	if !strings.Contains(out, `"main"`) {
		t.Fatal(out)
	}
	out, _ = run(t, "", 0, "tables", "main", "--demo", "--json")
	var catalog struct{ Tables []db.TableInfo }
	if err := json.Unmarshal([]byte(out), &catalog); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(catalog.Tables, db.TableInfo{Schema: "main", Name: "orders"}) ||
		!slices.Contains(catalog.Tables, db.TableInfo{Schema: "main", Name: "pending_orders", IsView: true}) {
		t.Fatalf("demo catalog: %s", out)
	}
	out, _ = run(t, "", 0, "--demo", "describe", "orders", "--json")
	var desc struct {
		Schema string
		Keys   []db.ForeignKey `json:"foreign_keys"`
	}
	if err := json.Unmarshal([]byte(out), &desc); err != nil {
		t.Fatal(err)
	}
	if desc.Schema != "main" || len(desc.Keys) != 1 || desc.Keys[0].Table != "customers" ||
		!slices.Equal(desc.Keys[0].Columns, []string{"customer_id"}) ||
		!slices.Equal(desc.Keys[0].References, []string{"customer_id"}) {
		t.Fatalf("demo relationship: %s", out)
	}
	out, _ = run(t, db.DemoQuery, 0, "query", "--demo", "--limit", "2", "--json")
	if !strings.Contains(out, "São Paulo") || !strings.Contains(out, `"row_count":2`) || !strings.Contains(out, `"truncated":true`) {
		t.Fatal(out)
	}
	run(t, "", 2, "--demo", "--conn", "other", "ping", "--json")
}

func TestConnectionProfilesCLI(t *testing.T) {
	isolatedCLI(t)
	const key = "LAZYDB_PROFILE_TEST_URL"
	const secret = "never_store_this"
	t.Setenv(key, "mysql://user:"+secret+"@host:badport/db")
	out, _ := run(t, "", 0, "connections", "add", "work", "--env", key, "--json")
	dir, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	saved, err := os.ReadFile(filepath.Join(dir, "lazydb", "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(saved, []byte(key)) || bytes.Contains(saved, []byte(secret)) || strings.Contains(out, secret) {
		t.Fatal("environment profile must persist only the reference")
	}
	_, msg := run(t, "", 1, "--conn", "work", "ping", "--json")
	if !json.Valid([]byte(msg)) || strings.Contains(msg, secret) {
		t.Fatal("invalid or unredacted profile error")
	}
	t.Setenv(key, "")
	run(t, "", 2, "ping", "--conn", "work")
	run(t, "", 2, "connections", "add", "work", "--env", key)
	run(t, "", 2, "connections", "add", "unsafe", "--dsn", "mysql://user:secret@host/db")

	// An empty SQLite file is a valid empty database. Its name exercises URI
	// escaping, and switching the environment variable must take effect live.
	path := filepath.Join(t.TempDir(), "São Paulo #100%.db")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(key, config.SQLiteDSN(path))
	checkPing(t, "sqlite", "--conn", "work")
	checkPing(t, "sqlite", "--sqlite", path)
	run(t, "", 0, "connections", "add", "disk", "--sqlite", path)
	run(t, "", 2, "connections", "remove", "work")
	out, _ = run(t, "", 0, "connections", "list", "--json")
	if strings.TrimSpace(out) != `{"connections":["work","disk"]}` {
		t.Fatal("expected names only and no unconfirmed deletion")
	}
	run(t, "", 0, "connections", "remove", "work", "--yes")
	run(t, "", 2, "ping", "--conn", "work")
	checkSelect(t, "sqlite", "--conn", "disk")
	run(t, "", 0, "connections", "remove", "disk", "--yes")
	checkSelect(t, "sqlite", "--sqlite", path)

	missing := filepath.Join(t.TempDir(), "missing.db")
	run(t, "", 1, "--sqlite", missing, "ping")
	run(t, "", 1, "connections", "add", "absent", "--sqlite", missing)
	_, msg = run(t, "", 1, "connections", "add", "bad", "--sqlite", "mysql://user:"+secret+"@host/db", "--json")
	if !json.Valid([]byte(msg)) || strings.Contains(msg, secret) {
		t.Fatal("invalid or unredacted SQLite profile error")
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Error("unexpected file created by CLI")
	}
}

func TestInvalidURLsAreRedacted(t *testing.T) {
	isolatedCLI(t)
	for _, driver := range []string{"postgres", "sqlite", "mysql", "mariadb", "sqlserver", "oracle", "cockroachdb"} {
		t.Run(driver, func(t *testing.T) {
			t.Setenv("LAZYDB_DSN", driver+"://user:never_print@host:badport/db")
			for _, format := range []string{"json", "table"} {
				_, msg := run(t, "", 1, "ping", "--format", format)
				if msg == "" || strings.Contains(msg, "never_print") || (format == "json" && !json.Valid([]byte(msg))) {
					t.Error("missing, malformed or unredacted error")
				}
				if format == "json" {
					checkErrorCode(t, msg, "invalid_profile", "check_profile")
				}
			}
		})
	}
}

func checkPing(t *testing.T, driver string, target ...string) {
	t.Helper()
	out, _ := run(t, "", 0, append([]string{"ping", "--json"}, target...)...)
	var r struct {
		OK                       bool
		Driver, Database, Schema string
	}
	if err := json.Unmarshal([]byte(out), &r); err != nil || !r.OK || r.Driver != driver || r.Database == "" || r.Schema == "" {
		t.Errorf("incomplete %s ping response", driver)
	}
}

func checkSelect(t *testing.T, driver string, target ...string) {
	t.Helper()
	from := ""
	if driver == "oracle" {
		from = " FROM dual"
	}
	// Two identical rows exercise truncation independently of server ordering.
	statement := "SELECT 42 AS sample_id, NULL AS memo" + from + " UNION ALL SELECT 42, NULL" + from
	out, _ := run(t, statement, 0, append([]string{"query", "--limit", "1", "--json"}, target...)...)
	checkHelpSchema(t, readCommandHelp(t, "query").Forms[0].Result, out, true)
	var r struct {
		Columns   []string
		Rows      [][]*string
		Count     int `json:"row_count"`
		Truncated bool
	}
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatal(err)
	}
	if !r.Truncated || r.Count != 1 || len(r.Rows) != 1 || len(r.Rows[0]) != 2 ||
		r.Rows[0][0] == nil || *r.Rows[0][0] != "42" || r.Rows[0][1] != nil ||
		!slices.EqualFunc(r.Columns, []string{"sample_id", "memo"}, strings.EqualFold) {
		t.Errorf("unexpected %s CLI query response: %s", driver, out)
	}
	checkReport(t, statement, target...)
	args := append([]string{"query", "--json"}, target...)
	_, msg := run(t, "SELECT 1; SELECT 2", 1, args...)
	checkErrorCode(t, msg, "invalid_input", "correct_input")
	_, msg = run(t, "SELECT * FROM lazydb_missing_91", 1, args...)
	checkErrorCode(t, msg, "operation_failed", "stop")
}

func TestDriverCLIIntegration(t *testing.T) {
	for driver, env := range map[string]string{
		"postgres":  "LAZYDB_TEST_DSN",
		"mysql":     "LAZYDB_TEST_MYSQL_DSN",
		"mariadb":   "LAZYDB_TEST_MARIADB_DSN",
		"sqlserver": "LAZYDB_TEST_SQLSERVER_DSN",
		"oracle":    "LAZYDB_TEST_ORACLE_DSN",
	} {
		t.Run(driver, func(t *testing.T) {
			dsn := os.Getenv(env)
			if dsn == "" {
				t.Skip("set " + env + " to an isolated test database")
			}
			isolatedCLI(t)
			t.Setenv("LAZYDB_DSN", dsn)
			checkPing(t, driver)
			checkSelect(t, driver)
			run(t, "", 0, "connections", "add", "fixture", "--env", env)
			if r := runDoctor(t, "", "--ping", "--conn", "fixture"); r.Driver != driver {
				t.Errorf("doctor did not identify %s", driver)
			}
		})
	}
}
