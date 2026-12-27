package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/zalando/go-keyring"
)

func isolatedKeyringCLI(t *testing.T) {
	t.Helper()
	isolatedCLI(t)
	keyring.MockInit()
	t.Cleanup(keyring.MockRestore)
}

func readProfileConfig(t *testing.T) string {
	t.Helper()
	path, err := config.Path()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestKeyringCLI(t *testing.T) {
	isolatedKeyringCLI(t)
	file := filepath.Join(t.TempDir(), "private file.db")
	if err := os.WriteFile(file, nil, 0600); err != nil {
		t.Fatal(err)
	}
	dsn := config.SQLiteDSN(file)
	out, _ := run(t, dsn+"\r\n", 0, "connections", "add", "client", "--keyring", "--production", "--json")
	if strings.TrimSpace(out) != `{"action":"add","name":"client"}` || strings.Contains(readProfileConfig(t), "private") {
		t.Fatal("profile output or config exposed database details")
	}
	cfg, err := config.Load()
	if err != nil || len(cfg.Connections) != 1 {
		t.Fatal("missing keyring profile")
	}
	c := cfg.Connections[0]
	if c.Keyring == "" || c != (config.Connection{Name: "client", Keyring: c.Keyring, Production: true}) {
		t.Fatal("expected an opaque reference and production flag")
	}
	out, _ = run(t, "", 0, "connections", "--json")
	if strings.TrimSpace(out) != `{"connections":["client"]}` {
		t.Fatal("expected names only")
	}
	checkPing(t, "sqlite", "--conn", "client")
	checkSelect(t, "sqlite", "--conn", "client")
	if out, _ = run(t, "", 0, "--conn", "client", "mcp"); out != "" {
		t.Fatal("unexpected output on MCP stdio")
	}
	run(t, "", 2, "connections", "add", "client", "--keyring")
	run(t, "", 2, "connections", "remove", "client")
	if got, err := c.ResolveDSN(); err != nil || got != dsn {
		t.Fatal("duplicate save or unconfirmed deletion affected the entry")
	}
	run(t, "", 0, "connections", "remove", "client", "--yes")
	if _, err := c.ResolveDSN(); err == nil {
		t.Fatal("profile removal must also delete the secret")
	}
}

func TestKeyringCLIRejectsUnsafeInput(t *testing.T) {
	isolatedKeyringCLI(t)
	const dsn = "postgres://test:do_not_emit@host.invalid/example"
	for _, args := range [][]string{
		{"connections", "add", "work", "--keyring", dsn},
		{"connections", "add", "work", "--keyring=" + dsn},
		{"connections", "add", "work", "--keyring", "--dsn", dsn},
		{"connections", "add", dsn, "--keyring"},
		{"connections", "add", "work", "--keyring", "--env", "TEST_URL"},
		{"connections", "add", "work", "--keyring", "--sqlite", dsn},
		{"connections", "add", "work", "--keyring", "--yes"},
		{"connections", "list", "--keyring"},
		{"connections", "remove", "work", "--keyring", "--yes"},
		{"--keyring", "ping"},
	} {
		_, msg := run(t, dsn, 2, args...)
		if strings.Contains(msg, "do_not_emit") {
			t.Fatal("argument leaked through error")
		}
	}
	for _, input := range []string{"", "\n", "  ", "do_not_emit", dsn + "\x00", dsn + "\n" + dsn, dsn + "\n\n",
		"postgres://test:do_not_emit@host.invalid:badport/db", dsn + strings.Repeat("x", 65536)} {
		_, msg := run(t, input, 2, "connections", "add", "work", "--keyring", "--json")
		if strings.Contains(msg, "do_not_emit") || !json.Valid([]byte(msg)) {
			t.Error("missing or unredacted URL validation error")
		}
	}
	var prompt bytes.Buffer
	reader, writer := io.Pipe()
	writer.CloseWithError(errors.New(dsn))
	if _, err := readProfileDSN(reader, &prompt); err == nil || strings.Contains(err.Error(), "do_not_emit") || prompt.Len() != 0 {
		t.Fatal("failed private input must be redacted")
	}
	if users, err := keyring.ListUsers("lazydb"); err != nil || len(users) != 0 {
		t.Fatal("invalid inputs must not provision secrets")
	}
}

func TestKeyringCLIMigration(t *testing.T) {
	isolatedKeyringCLI(t)
	cfg := &config.Config{}
	legacy := config.Connection{Name: "old", Host: "host.invalid", Port: 5432, Database: "example", Username: "dummy", Password: "do_not_emit", SSLMode: "verify-full", Production: true}
	env := config.Connection{Name: "work", Env: "WORK_URL"}
	cfg.AddConnection(legacy)
	cfg.AddConnection(env)
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	before := readProfileConfig(t)
	run(t, "", 2, "connections", "migrate", "old", "--keyring")
	run(t, "", 2, "connections", "migrate", "old", "--yes")
	run(t, "", 2, "connections", "migrate", "work", "--keyring", "--yes")
	if readProfileConfig(t) != before {
		t.Fatal("unconfirmed migration modified the config")
	}

	keyring.MockInitWithError(errors.New("do_not_emit"))
	_, msg := run(t, "", 1, "connections", "migrate", "old", "--keyring", "--yes")
	if strings.Contains(msg, "do_not_emit") || readProfileConfig(t) != before {
		t.Fatal("failed migration must keep the old profile and hide errors")
	}
	keyring.MockInit()
	out, _ := run(t, "", 0, "connections", "migrate", "old", "--keyring", "--yes")
	if strings.TrimSpace(out) != `{"action":"migrate","name":"old"}` || strings.Contains(readProfileConfig(t), "do_not_emit") {
		t.Fatal("migration exposed old credentials")
	}
	saved, err := config.Load()
	if err != nil || len(saved.Connections) != 2 || saved.ActiveConnIndex != 1 || saved.Connections[1] != env {
		t.Fatal("migration altered another profile or the selection")
	}
	c := saved.Connections[0]
	if c.Keyring == "" || c != (config.Connection{Name: "old", Keyring: c.Keyring, Production: true}) {
		t.Fatal("inline fields remain after migration")
	}
	if dsn, err := c.ResolveDSN(); err != nil || dsn != legacy.DSN() {
		t.Error("target changed during migration")
	}
	run(t, "", 2, "connections", "migrate", "old", "--keyring", "--yes")
}

func TestKeyringCLIFailures(t *testing.T) {
	isolatedKeyringCLI(t)
	const dsn = "mysql://test:do_not_emit@host.invalid/example?invalid=1"
	run(t, dsn, 0, "connections", "add", "client", "--keyring")
	_, msg := run(t, "", 1, "--conn", "client", "ping")
	if strings.Contains(msg, "do_not_emit") {
		t.Fatal("driver startup failure exposed the URL")
	}
	t.Setenv("LAZYDB_DSN", db.DemoDSN)
	before := readProfileConfig(t)
	keyring.MockInitWithError(errors.New("do_not_emit"))
	for _, args := range [][]string{
		{"--conn", "client", "ping"},
		{"--conn", "client", "mcp"},
		{"connections", "add", "new", "--keyring"},
		{"connections", "remove", "client", "--yes"},
	} {
		_, msg := run(t, dsn, 1, args...)
		if strings.Contains(msg, "do_not_emit") || !strings.Contains(msg, "keyring") || readProfileConfig(t) != before {
			t.Fatal("provider failure modified config or exposed a secret")
		}
	}
	run(t, "", 0, "connections")
	run(t, "", 0, "connections", "add", "env", "--env", "LAZYDB_DSN")
	checkPing(t, "sqlite", "--conn", "env")
	keyring.MockInit() // missing entry
	_, msg = run(t, "", 1, "--conn", "client", "ping")
	if !strings.Contains(msg, "missing") {
		t.Fatal("a missing keyring entry must not use the environment fallback")
	}
	run(t, "", 0, "connections", "remove", "client", "--yes")
}

func TestConnectionsAddClientRollback(t *testing.T) {
	isolatedKeyringCLI(t)
	const dsn = "postgres://user:never_print@host.invalid/db"
	cfg := &config.Config{Clients: []config.Client{{Name: "North", Profiles: []string{"dev"}}}}
	if err := cfg.AddKeyring("dev", false, dsn); err != nil {
		t.Fatal(err)
	}
	dev := *cfg.ActiveConnection()
	// Block the final rename even when running as root.
	path, err := config.Path()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path, path+".bak"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	for _, o := range []options{{client: "North", keyring: true}, {client: "North", env: "STAGE_URL"}} {
		var out, stderr bytes.Buffer
		p := printer{out: &out, err: &stderr, machine: true}
		if code := p.profiles(cfg, []string{"add", "stage"}, o, strings.NewReader(dsn)); code != 1 ||
			out.Len() != 0 || !json.Valid(stderr.Bytes()) || strings.Contains(stderr.String(), "never_print") {
			t.Fatal("expected a safe save failure")
		}
		if cfg.ActiveConnIndex != 0 || !slices.Equal(cfg.Connections, []config.Connection{dev}) ||
			!slices.Equal(cfg.Clients[0].Profiles, []string{"dev"}) {
			t.Fatal("failed save changed profiles or membership")
		}
		if users, err := keyring.ListUsers("lazydb"); err != nil || !slices.Equal(users, []string{dev.Keyring}) {
			t.Fatal("failed save left an orphan or deleted a working keyring entry")
		}
	}
}
