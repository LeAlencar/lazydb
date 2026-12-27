package cli

import (
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgproto3"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/sshtunnel"
	"github.com/zalando/go-keyring"
)

func runDoctor(t *testing.T, wantCode string, args ...string) doctorReport {
	t.Helper()
	status := 0
	if wantCode != "" {
		status = 1
	}
	out, msg := run(t, "", status, append([]string{"doctor", "--json"}, args...)...)
	var result doctorReport
	if err := json.Unmarshal([]byte(out+msg), &result); err != nil || result.OK != (status == 0) ||
		result.Error["code"] != wantCode || len(result.Checks) == 0 || strings.Contains(out+msg, "do_not_emit") {
		t.Fatalf("expected safe diagnostics with failure code %q", wantCode)
	}
	if status != 0 && result.Error["message"] == "" {
		t.Fatal("missing error message")
	}
	return result
}

func TestDoctorConfiguration(t *testing.T) {
	isolatedCLI(t)
	path, err := config.Path()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{
		`null`, `{"do_not_emit":`, `{"connections":[{"ssh":{"password":"do_not_emit"}}]}`,
	} {
		if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		r := runDoctor(t, "config_invalid", "--ping", "--demo")
		if r.Driver != "" || r.Checks[len(r.Checks)-1].Status != "skipped" {
			t.Fatal("ping attempted despite invalid config")
		}
	}

	cfg := &config.Config{
		Keybindings: map[string]string{"do_not_emit": "x"},
		Connections: []config.Connection{
			{Name: "a", Driver: "do_not_emit", Password: "do_not_emit"},
			{Name: "b", Env: "invalid do_not_emit"},
			{Name: "c", Env: "DOCTOR_FIXTURE"},
			{Name: "c", Env: "DOCTOR_FIXTURE"},
		},
	}
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	r := runDoctor(t, "preferences_invalid")
	for i, code := range map[int]string{0: "profile_driver", 1: "profile_env", 3: "profile_name"} {
		found := false
		for _, c := range r.Checks {
			if c.ProfileIndex != nil && *c.ProfileIndex == i && c.Code == code && c.Status == "error" {
				found = true
			}
		}
		if !found {
			t.Errorf("missing %s at profile index %d", code, i)
		}
	}
	_, msg := run(t, "", 1, "doctor", "--format", "table")
	if strings.Contains(msg, "do_not_emit") || !strings.Contains(msg, "connections[0]") {
		t.Fatal("human output should identify the failing profile by index")
	}
	if err := config.Save(&config.Config{ActiveConnIndex: 2}); err != nil {
		t.Fatal(err)
	}
	runDoctor(t, "active_index")
}

func TestDoctorPermissions(t *testing.T) {
	isolatedCLI(t)
	if err := config.Save(&config.Config{}); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		r := runDoctor(t, "")
		if r.Checks[0].Name != "permissions" || r.Checks[0].Status != "skipped" {
			t.Fatal("Windows has no POSIX mode check")
		}
		return
	}
	path, err := config.Path()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	r := runDoctor(t, "config_permissions", "--ping", "--demo")
	if !strings.Contains(r.Error["message"], "chmod 600") || r.Driver != "" {
		t.Fatal("expected remediation before ping")
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0644 {
		t.Fatal("doctor modified file permissions")
	}
}

func TestDoctorExplicitProfiles(t *testing.T) {
	isolatedKeyringCLI(t)
	path := filepath.Join(t.TempDir(), "do_not_emit #1%.db")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DOCTOR_FIXTURE", "")
	run(t, "", 0, "connections", "add", "env", "--env", "DOCTOR_FIXTURE")
	run(t, config.SQLiteDSN(path), 0, "connections", "add", "do_not_emit", "--keyring")
	original := readProfileConfig(t)
	for _, target := range [][]string{
		{"--conn", "do_not_emit"}, {"--sqlite", path}, {"--dsn", config.SQLiteDSN(path)}, {"--demo"},
	} {
		r := runDoctor(t, "", append([]string{"--ping"}, target...)...)
		if r.Driver != "sqlite" || r.Checks[len(r.Checks)-1].Status != "ok" {
			t.Fatal("missing SQLite ping result")
		}
	}
	keyring.MockInitWithError(errors.New("do_not_emit"))
	t.Setenv("LAZYDB_DSN", db.DemoDSN)
	// The active profile has an unavailable keyring and the other variable
	// is unset. Neither should be resolved by the offline checks.
	if r := runDoctor(t, ""); r.Driver != "" {
		t.Fatal("selected a driver offline")
	}
	runDoctor(t, "keyring_unavailable", "--ping", "--conn", "do_not_emit")
	runDoctor(t, "profile_missing", "--ping", "--conn", "missing_do_not_emit")
	runDoctor(t, "environment_missing", "--ping", "--conn", "env")
	t.Setenv("DOCTOR_FIXTURE", config.SQLiteDSN(path))
	runDoctor(t, "", "--ping", "--conn", "env")
	if readProfileConfig(t) != original {
		t.Fatal("doctor changed the config")
	}
	missing := path + "-missing"
	runDoctor(t, "sqlite_file", "--ping", "--sqlite", missing)
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatal("doctor created the missing SQLite file")
	}
}

func TestDoctorNoImplicitHostOrSSHFallback(t *testing.T) {
	isolatedCLI(t)
	for _, dsn := range []string{
		"postgres:///db", "user=do_not_emit", "POSTGRES://host/db?sslmode=disable",
		"postgres://host/db?host=", "postgres://one,two/db", "other://do_not_emit@host/db",
	} {
		runDoctor(t, "driver_url", "--ping", "--dsn", dsn)
	}
	cfg := &config.Config{Connections: []config.Connection{{
		Name: "tunnel", Env: "DOCTOR_FIXTURE", SSH: &sshtunnel.Config{
			User: "reader", Host: "jump.invalid", KnownHosts: filepath.Join(t.TempDir(), "do_not_emit"),
		},
	}}}
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DOCTOR_FIXTURE", "postgres://reader:do_not_emit@localhost/db")
	runDoctor(t, "")
	runDoctor(t, "ssh_failed", "--ping", "--conn", "tunnel")
}

func TestDoctorServerError(t *testing.T) {
	isolatedCLI(t)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		c.SetDeadline(time.Now().Add(5 * time.Second))
		p := pgproto3.NewBackend(c, c)
		if _, err := p.ReceiveStartupMessage(); err != nil {
			return
		}
		p.Send(&pgproto3.ErrorResponse{Severity: "FATAL", Code: "28P01", Message: "do_not_emit", Hint: "do_not_emit"})
		p.Flush()
	}()
	dsn := "postgresql://do_not_emit@" + l.Addr().String() + "/do_not_emit?sslmode=disable"
	runDoctor(t, "access_denied", "--ping", "--dsn", dsn, "--timeout", "5s")
	// No more connections are accepted by the fixture.
	runDoctor(t, "timeout", "--ping", "--dsn", dsn, "--timeout", "50ms")
}
