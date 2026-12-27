package secretref

import (
	"context"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func testFields() OPFields {
	return OPFields{
		Item: "op://Team 1/DB-prod", Driver: "postgres", HostField: "Network/Server Name",
		PortField: "port", DatabaseField: "database", UsernameField: "username", PasswordField: "password",
	}
}

func fakeFields(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX fake executable")
	}
	dir, err := filepath.Abs("testdata")
	if err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(t.TempDir(), "calls")
	t.Setenv("PATH", dir)
	t.Setenv("LAZYDB_FAKE_LOG", log)
	t.Setenv("LAZYDB_FAKE_REF", testFields().Item)
	t.Setenv("LAZYDB_FAKE_MODE", "")
	return log
}

func TestOPFieldsValidation(t *testing.T) {
	log := fakeFields(t)
	valid := testFields()
	for _, change := range []func(*OPFields){
		func(m *OPFields) { m.Driver = "sqlite" },
		func(m *OPFields) { m.Driver = "" },
		func(m *OPFields) { m.Driver = "oracle" },
		func(m *OPFields) { m.Item += "/field" },
		func(m *OPFields) { m.Item = "bw://item/password" },
		func(m *OPFields) { m.Item = "op://a/" },
		func(m *OPFields) { m.Item = "op://a/$(command)" },
		func(m *OPFields) { m.HostField = "op://other/item/host" },
		func(m *OPFields) { m.PortField = "host/../port" },
		func(m *OPFields) { m.PortField = "section/" },
		func(m *OPFields) { m.PortField = "port?attribute=value" },
		func(m *OPFields) { m.UsernameField = "PASSword" },
		func(m *OPFields) { m.ServiceField = "also_service" },
		func(m *OPFields) { m.DatabaseField = "" },
		func(m *OPFields) { m.UsernameField = "" },
		func(m *OPFields) { m.PasswordField = "" },
		func(m *OPFields) { m.PasswordField = strings.Repeat("a", 4096) },
	} {
		m := valid
		change(&m)
		if got, err := m.Resolve(t.Context(), 5432); got != "" || err != errMapping {
			t.Fatal("accepted invalid mapping")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if dsn, err := valid.Resolve(ctx, 5432); !errors.Is(err, context.Canceled) || dsn != "" {
		t.Fatal("ignored caller cancellation")
	}
	if _, err := os.Stat(log); !os.IsNotExist(err) {
		t.Fatal("offline validation or cancelled request reached provider")
	}
}

func TestOPFieldsFreshReads(t *testing.T) {
	log := fakeFields(t)
	m := testFields()
	for _, password := range []string{"do_not_emit", "rotated:@\u00e9/# &?+"} {
		t.Setenv("LAZYDB_FAKE_PASSWORD", password)
		dsn, err := m.Resolve(t.Context(), 5432)
		if err != nil {
			t.Fatal(err)
		}
		u, err := url.Parse(dsn)
		if err != nil || u.Host != "db.invalid:15432" {
			t.Fatal("incorrect target")
		}
		if got, ok := u.User.Password(); !ok || got != password {
			t.Fatal("missing or stale password")
		}
	}
	var calls string
	for _, field := range []string{m.HostField, m.PortField, m.DatabaseField, m.UsernameField, m.PasswordField} {
		calls += "read --no-newline " + m.Item + "/" + field + "\n"
	}
	if got, err := os.ReadFile(log); err != nil || string(got) != calls+calls {
		t.Fatal("unexpected provider arguments or lookup count")
	}
	m.PasswordField = "missing"
	if dsn, err := m.Resolve(t.Context(), 5432); err != errRead || dsn != "" {
		t.Fatal("used stale credentials for missing field")
	}
}

func TestOPFieldsFailClosed(t *testing.T) {
	fakeFields(t)
	m := testFields()
	for _, tc := range []struct{ key, value string }{
		{"HOST", ""}, {"HOST", "db.invalid,other"}, {"HOST", "x:5432"}, {"HOST", "user@host"},
		{"HOST", "host?sslmode=disable"}, {"HOST", "https://host"}, {"HOST", "127.0.0.1/path"},
		{"HOST", "[::1]:5432"}, {"HOST", "[host]"}, {"HOST", "::1%zone"}, {"HOST", " db.invalid"},
		{"HOST", "host)(CONNECT_DATA="}, {"HOST", "x..y"}, {"HOST", "db\\instance"},
		{"PORT", ""}, {"PORT", "-1"}, {"PORT", "0"}, {"PORT", "65536"}, {"PORT", "1?foo=bar"},
		{"DB", ""}, {"DB", "/"}, {"USER", ""}, {"USER", "  "}, {"USER", "a\rb"},
		{"PASSWORD", ""}, {"PASSWORD", "do_not_emit\n"}, {"PASSWORD", "do_not_emit\xff"},
		{"PASSWORD", strings.Repeat("a", maxURLBytes)}, {"MODE", "locked"}, {"MODE", "denied"}, {"MODE", "flood"},
	} {
		t.Run(tc.key, func(t *testing.T) {
			t.Setenv("LAZYDB_FAKE_"+tc.key, tc.value)
			if dsn, err := m.Resolve(t.Context(), 5432); err == nil || dsn != "" || strings.Contains(err.Error(), "do_not_emit") {
				t.Fatal("invalid field accepted or provider output disclosed")
			}
		})
	}
	for _, driver := range []string{"mysql", "mariadb", "oracle"} {
		m.Driver = driver
		t.Setenv("LAZYDB_FAKE_DB", "db/path")
		if driver == "oracle" {
			m.ServiceField, m.DatabaseField = "service", ""
			t.Setenv("LAZYDB_FAKE_DB", "service)(SERVER=OTHER")
		}
		if dsn, err := m.Resolve(t.Context(), 1234); dsn != "" || err != errField {
			t.Fatal("invalid database or service")
		}
	}
	t.Setenv("LAZYDB_FAKE_MODE", "slow")
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if dsn, err := m.Resolve(ctx, 1521); dsn != "" || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("caller deadline ignored")
	}
	t.Setenv("PATH", t.TempDir())
	if dsn, err := m.Resolve(t.Context(), 1521); dsn != "" || err == nil || !strings.Contains(err.Error(), "PATH") {
		t.Fatal("missing provider allowed")
	}
}
