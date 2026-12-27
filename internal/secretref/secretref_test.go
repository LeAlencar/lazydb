package secretref

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestReferences(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	for _, ref := range []Reference{"op://work/acme/database_url", "op://Team 1/DB-prod/field.name"} {
		if err := ref.Validate(); err != nil {
			t.Fatal(err)
		}
	}
	for _, ref := range []Reference{
		"", "unknown://work/item/field", "OP://work/item/field", "op://work/item",
		"op://work//field", "op:///item/field", "op://work/item/", "op://work/item/field/extra",
		"op://work/item/..", "op://./item/field", "op://work/item/ field", "op://work/item/field\n",
		"op://work/item/field?attribute=otp", "op://work/item/field#fragment", "op://work/item/%2F",
		"op://user:do_not_emit@work/item/pass", "op://work/item/$SECRET", "op://work/$(command)/field",
		Reference("op://work/item/" + strings.Repeat("x", 4096)),
	} {
		if err := ref.Validate(); err != errReference {
			t.Error("accepted invalid reference")
		}
		if dsn, err := ref.Resolve(t.Context()); err != errReference || dsn != "" {
			t.Fatal("invalid reference reached provider")
		}
	}
}

func TestServerURL(t *testing.T) {
	for _, url := range []string{
		"postgres://user:p%40ss@host/db?sslmode=verify-full", "postgresql://[::1]:5432/db",
		"mysql://user@db/data?tls=true", "mariadb://user@db/data", "sqlserver://host?database=data",
		"oracle://user:pass@host/service",
	} {
		if !serverURL(url) {
			t.Error("rejected server URL")
		}
	}
	for _, url := range []string{
		"", "password", "host=db dbname=data", "postgres:///db", "POSTGRES://host/db", "postgres:db",
		"sqlite:/tmp/data", "demo:", "http://host/db", "op://work/item/pass", "postgres://host:/db",
		"postgres://host:0/db", "mysql://host:bad/db", "oracle://host:65536/db", "postgres://one,two/db",
		"postgres://host/db?key=%xx", "postgres://host/db?host=other", "postgres://host/db?service=other",
		"postgres://host/db#", "postgres://host/db#fragment", "postgres://host/db\x00", "postgres://host/\xff",
		"postgres://host/db ", "postgres://host/db\n", "postgres://host/db\r\npostgres://host/db",
		"postgres://host/dbpostgres://host/db",
	} {
		if serverURL(url) {
			t.Error("accepted malformed or non-server URL")
		}
	}
}

func TestOP(t *testing.T) {
	const ref Reference = "op://Team 1/DB-production/database_url"
	t.Setenv("OP_DEBUG", "true")
	t.Setenv("OP_CACHE", "true")
	t.Setenv("OP_BIOMETRIC_UNLOCK_ENABLED", "true")
	checkProvider(t, ref, "read "+string(ref))
}

func checkProvider(t *testing.T, ref Reference, call string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX fake executable")
	}
	const dsn = "postgres://user:do_not_emit@localhost/db"
	t.Setenv("PATH", t.TempDir())
	if got, err := ref.Resolve(t.Context()); got != "" || err == nil || !strings.Contains(err.Error(), "PATH") {
		t.Fatal("missing CLI did not fail safely")
	}
	dir, err := filepath.Abs("testdata")
	if err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(t.TempDir(), "calls")
	t.Setenv("PATH", dir)
	t.Setenv("LAZYDB_FAKE_LOG", log)
	t.Setenv("LAZYDB_FAKE_REF", string(ref))
	t.Setenv("LAZYDB_FAKE_MODE", "")
	maxURL := dsn + strings.Repeat("a", maxURLBytes-len(dsn))
	for _, secret := range []string{dsn, dsn + "2\n", maxURL + "\r\n"} {
		t.Setenv("LAZYDB_FAKE_VALUE", secret)
		if got, err := ref.Resolve(t.Context()); err != nil || got != strings.TrimRight(secret, "\r\n") {
			t.Fatal("did not read the current value", err)
		}
	}
	data, err := os.ReadFile(log)
	if err != nil || string(data) != strings.Repeat(call+"\n", 3) {
		t.Fatal("wrong executable arguments or stale result")
	}
	for _, tc := range []struct{ mode, value string }{
		{"locked", dsn}, {"denied", dsn}, {"", ""}, {"", "do_not_emit"}, {"", dsn + "\n\n"},
		{"", dsn + "\n" + dsn}, {"", maxURL + "x"}, {"flood", dsn},
	} {
		t.Setenv("LAZYDB_FAKE_MODE", tc.mode)
		t.Setenv("LAZYDB_FAKE_VALUE", tc.value)
		got, err := ref.Resolve(t.Context())
		if got != "" || err == nil || strings.Contains(err.Error(), "do_not_emit") || errors.Is(err, context.DeadlineExceeded) {
			t.Fatal("exposed output or did not reject invalid provider response promptly")
		}
	}
	t.Setenv("LAZYDB_FAKE_MODE", "slow")
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if got, err := ref.Resolve(ctx); got != "" || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("provider did not honor shorter timeout")
	}
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	if err := os.Remove(log); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { _, err := ref.Resolve(ctx); done <- err }()
	deadline := time.Now().Add(3 * time.Second)
	for {
		if _, err := os.Stat(log); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("fake command did not start")
		}
		time.Sleep(5 * time.Millisecond)
	}
	stop()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal("unexpected cancellation result")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("provider did not stop")
	}
}
