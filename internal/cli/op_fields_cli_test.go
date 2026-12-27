package cli

import (
	"bytes"
	"encoding/json"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lealencar/lazydb/internal/config"
)

const opItem = "op://work/acme"

func TestOPFieldsOfflineCLI(t *testing.T) {
	log := fakeSecretProvider(t, opItem)
	run(t, "", 0, "clients", "add", "north")
	out, _ := run(t, "", 0, "connections", "add", "prod", "--op-item", opItem, "--op-driver", "oracle",
		"--op-host-field", "Network/Server Name", "--op-port-field", "port", "--op-service-field", "PDB", "--production",
		"--client", "north", "--ssh", "reader@jump.invalid", "--json")
	if strings.TrimSpace(out) != `{"action":"add","client":"north","name":"prod"}` {
		t.Fatal("unexpected profile receipt")
	}
	cfg, err := config.Load()
	if err != nil || len(cfg.Connections) != 1 {
		t.Fatal("failed to save profile")
	}
	c := cfg.Connections[0]
	m := c.OPFields
	if !c.Production || c.SSH == nil || cfg.ClientForProfile(c.Name) != "north" || c.DSN() != "" ||
		c.Engine().ID != "oracle" || m.Item != opItem || m.DatabaseField != "" || m.ServiceField != "PDB" ||
		m.PortField != "port" || m.HostField != "Network/Server Name" || m.UsernameField != "username" || m.PasswordField != "password" {
		t.Fatal("incorrect profile settings")
	}
	form := readCommandHelp(t, "connections add").Forms[0]
	if !slices.Contains(form.ExactlyOne, "op-item") || !slices.Equal(form.Flags["op-driver"].Enum, opDrivers) ||
		!slices.Contains(form.Flags["op-password-field"].Requires, "op-item") {
		t.Fatal("missing field mapping help")
	}
	const manifest = `{"version":1,"profiles":[{"name":"test","op_fields":{"driver":"mysql","item":"op://private/item","host_field":"server","database_field":"schema","username_field":"user","password_field":"secret"}}]}`
	for _, mode := range []string{"--dry-run", "--apply"} {
		out, _ = run(t, manifest, 0, "connections", "import", "-f", "-", mode, "--json")
		if !strings.Contains(out, `"source":"op_fields"`) || strings.Contains(out, "private") || strings.Contains(out, "password_field") {
			t.Fatal("unsafe import receipt")
		}
	}
	for _, args := range [][]string{
		{"connections"}, {"config", "check"}, {"doctor"}, {"clients"}, {"--help", "--json"},
		{"--conn", "prod", "report", "SELECT 1", "--csv", "unused.csv", "--dry-run"},
		{"--conn", "test", "sql", "SELECT 1"},
	} {
		if out, _ := run(t, "", 0, args...); strings.Contains(out, opItem) || strings.Contains(out, "Network/Server Name") {
			t.Fatal("discovery exposed selectors")
		}
	}
	for _, shell := range []string{"bash", "zsh", "fish"} {
		if out, _ := run(t, "", 0, "completion", shell); !strings.Contains(out, "op-item") || !strings.Contains(out, strings.Join(opDrivers, " ")) {
			t.Fatal("missing shell completions")
		}
	}
	before := readProfileConfig(t)
	register := []string{"connections", "add", "bad", "--op-item", opItem, "--op-driver", "postgres"}
	for _, extra := range [][]string{
		{"--op-service-field", "service"}, {"--op-port-field", ""}, {"--op-host-field", "op://work/do_not_emit/host"},
		{"--op-password-field", "do_not_emit?attr=value"}, {"--op-driver", "mysql"}, {"--op-item", opItem},
		{"--secret-ref", testSecretRef}, {"--env", ""}, {"--keyring=false"}, {"--sqlite", "x"}, {"--demo"},
		{"--dsn", "do_not_emit"}, {"--conn", "prod"}, {"--production=do_not_emit"}, {"--op-host-field", "host", "--op-host-field", "other"},
	} {
		if _, msg := run(t, "", 2, append(register, extra...)...); strings.Contains(msg, "do_not_emit") {
			t.Fatal("invalid flags disclosed input")
		}
	}
	for _, args := range [][]string{
		{"connections", "add", "bad", "--op-driver", "postgres"}, {"connections", "add", "bad", "--op-item", opItem},
		{"connections", "add", "bad", "--op-item", opItem, "--op-driver", "sqlite"},
		{"connections", "add", "bad", "--op-item", testSecretRef, "--op-driver", "mysql"},
		{"connections", "add", "bad", "--env", "URL", "--op-port-field", "port"},
		{"connections", "migrate", "prod", "--keyring", "--yes"}, {"--op-item", opItem},
		{"ping", "--op-item", opItem}, {"mcp", "--op-driver", "postgres"}, {"connections", "--op-password-field", "password"},
	} {
		run(t, "", 2, args...)
	}
	if readProfileConfig(t) != before {
		t.Fatal("failed registration modified config")
	}
	run(t, "", 0, "connections", "remove", "test", "--yes")
	if _, err := os.Stat(log); !os.IsNotExist(err) {
		t.Fatal("offline operation invoked provider")
	}
}

func TestOPFieldsFailuresCLI(t *testing.T) {
	log := fakeSecretProvider(t, opItem)
	dir := filepath.Join(t.TempDir(), "audit")
	t.Setenv("LAZYDB_AUDIT_DIR", dir)
	run(t, "", 0, "connections", "add", "reader", "--op-item", opItem, "--op-driver", "postgres", "--op-port-field", "port")
	before := readProfileConfig(t)
	t.Setenv("LAZYDB_FAKE_PASSWORD", "")
	for _, args := range [][]string{
		{"--conn", "reader", "ping"}, {"mcp", "--policy", secretPolicy(t, "")}, {"query", "--conn", "reader", "SELECT 1"},
	} {
		if _, msg := run(t, "", 1, args...); !json.Valid([]byte(msg)) || strings.Contains(msg, "private_") || strings.Contains(msg, opItem) {
			t.Fatal("missing password exposed data")
		}
	}
	runDoctor(t, "secret_unavailable", "--ping", "--conn", "reader")
	t.Setenv("LAZYDB_FAKE_MODE", "slow")
	if _, msg := run(t, "", 1, "mcp", "--policy", secretPolicy(t, "[limits]\ntimeout_ms=100")); !strings.Contains(msg, `"code":"timeout"`) {
		t.Fatal("MCP policy deadline ignored")
	}
	t.Setenv("LAZYDB_FAKE_MODE", "")
	t.Setenv("LAZYDB_FAKE_PASSWORD", "do_not_emit:@#")
	// Fail the handshake on loopback without sending any credentials.
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			conn.Close()
		}
	}()
	host, port, _ := net.SplitHostPort(listener.Addr().String())
	t.Setenv("LAZYDB_FAKE_HOST", host)
	t.Setenv("LAZYDB_FAKE_PORT", port)
	if _, msg := run(t, "", 1, "--conn", "reader", "ping"); !strings.Contains(msg, "cannot open saved database connection") ||
		strings.Contains(msg, "private_") || strings.Contains(msg, "do_not_emit") || strings.Contains(msg, host) {
		t.Fatal("driver error was not redacted")
	}
	events, err := os.ReadFile(filepath.Join(dir, "audit.jsonl"))
	calls, callErr := os.ReadFile(log)
	if err != nil || callErr != nil || readProfileConfig(t) != before || bytes.Contains(events, []byte(opItem)) {
		t.Fatal("invalid audit or persisted resolved data")
	}
	for _, value := range []string{"do_not_emit", "private_user", "private_db", host} {
		if bytes.Contains(events, []byte(value)) || bytes.Contains(calls, []byte(value)) {
			t.Fatal("resolved value in audit or arguments")
		}
	}
}

func TestOPFieldsPostgres(t *testing.T) {
	log, password := registerFixtureFields(t, "postgres", "LAZYDB_TEST_DSN")
	var calls string
	for _, field := range []string{"host", "port", "database", "username", "password"} {
		calls += "read --no-newline " + opItem + "/" + field + "\n"
	}
	checkSavedPostgres(t, log, calls, "read --no-newline "+opItem+"/host\n", password)
}

func TestOPFieldsOracle(t *testing.T) {
	registerFixtureFields(t, "oracle", "LAZYDB_TEST_ORACLE_DSN")
	checkPing(t, "oracle", "--conn", "reader")
	checkSelect(t, "oracle", "--conn", "reader")
}

func registerFixtureFields(t *testing.T, driver, key string) (string, string) {
	t.Helper()
	dsn := os.Getenv(key)
	if dsn == "" {
		t.Skip("set " + key + " to run database tests")
	}
	log := fakeSecretProvider(t, opItem)
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal("invalid fixture")
	}
	password, _ := u.User.Password()
	t.Setenv("LAZYDB_FAKE_HOST", u.Hostname())
	t.Setenv("LAZYDB_FAKE_PORT", u.Port())
	t.Setenv("LAZYDB_FAKE_DB", strings.TrimPrefix(u.Path, "/"))
	t.Setenv("LAZYDB_FAKE_USER", u.User.Username())
	t.Setenv("LAZYDB_FAKE_PASSWORD", password)
	run(t, "", 0, "connections", "add", "reader", "--op-item", opItem, "--op-driver", driver, "--op-port-field", "port", "--production")
	return log, password
}
