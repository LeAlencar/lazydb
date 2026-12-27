package config

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/zalando/go-keyring"
)

const dummyDSN = "postgres://dummy:never_print@host.invalid/example"

func isolateKeyring(t *testing.T) {
	t.Helper()
	keyring.MockInit()
	t.Cleanup(keyring.MockRestore)
	dir := t.TempDir()
	for _, env := range []string{"XDG_CONFIG_HOME", "HOME", "APPDATA", "USERPROFILE"} {
		t.Setenv(env, dir)
	}
}

func TestKeyringReferencesAndOwnership(t *testing.T) {
	isolateKeyring(t)
	cfg := &Config{}
	for _, name := range []string{"first", "second"} {
		if err := cfg.AddKeyring(name, true, dummyDSN); err != nil {
			t.Fatal(err)
		}
	}
	first, second := cfg.Connections[0], cfg.Connections[1]
	if first.Keyring == second.Keyring || !keyringRef.MatchString(first.Keyring) ||
		first != (Connection{Name: "first", Production: true, Keyring: first.Keyring}) {
		t.Fatal("expected unique opaque keyring references")
	}
	if first.DSN() != "" {
		t.Fatal("DSN must not resolve a keyring reference")
	}
	for _, altered := range []Connection{
		{Name: "second", Keyring: first.Keyring},
		{Name: "first", Keyring: first.Keyring, Env: "DUMMY_URL"},
		{Name: "first", Keyring: first.Keyring, Password: "never_print"},
		{Name: "first", Keyring: "other-service"},
	} {
		if dsn, err := altered.ResolveDSN(); dsn != "" || err == nil || strings.Contains(err.Error(), "never_print") {
			t.Error("invalid or mismatched reference resolved")
		}
		if err := (&Config{Connections: []Connection{altered}}).DeleteProfile(0); err == nil {
			t.Error("invalid or mismatched entry deleted")
		}
	}
	if err := (&Config{Connections: []Connection{first, first}}).DeleteProfile(0); err == nil {
		t.Error("shared entry deleted")
	}
	if err := Save(&Config{Connections: []Connection{{Name: first.Name, Keyring: first.Keyring, Password: "never_print"}}}); err == nil {
		t.Error("accepted credentials alongside a reference")
	}
	if err := cfg.DeleteProfile(0); err != nil {
		t.Fatal(err)
	}
	if _, err := first.ResolveDSN(); !errors.Is(err, errMissingSecret) {
		t.Error("deleted entry still present")
	}
	if dsn, err := second.ResolveDSN(); err != nil || dsn != dummyDSN || cfg.ActiveConnIndex != 0 {
		t.Error("other profile was affected")
	}
}

func TestKeyringSaveRollback(t *testing.T) {
	isolateKeyring(t)
	cfg := &Config{ActiveConnIndex: -1}
	if err := cfg.AddKeyring("other", false, dummyDSN); err != nil {
		t.Fatal(err)
	}
	other := *cfg.ActiveConnection()
	legacy := Connection{Name: "old", Host: "host.invalid", Port: 5432, Database: "example", Username: "dummy", Password: "never_print"}
	cfg.AddConnection(legacy)

	// Make atomic replacement fail, even when the tests run as root.
	path, err := Path()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path, path+".bak"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if cfg.MigrateKeyring(1) == nil || cfg.AddKeyring("new", false, dummyDSN) == nil || cfg.DeleteProfile(0) == nil {
		t.Fatal("expected config write failures")
	}
	if cfg.ActiveConnIndex != 1 || !slices.Equal(cfg.Connections, []Connection{other, legacy}) {
		t.Error("failed save changed in-memory profiles")
	}
	if users, err := keyring.ListUsers(keyringService); err != nil || !slices.Equal(users, []string{other.Keyring}) {
		t.Error("failed save left an orphan or deleted a working entry")
	}
}

func TestKeyringDeletionFailureRestoresProfile(t *testing.T) {
	isolateKeyring(t)
	cfg := &Config{}
	if err := cfg.AddKeyring("client", true, dummyDSN); err != nil {
		t.Fatal(err)
	}
	client := *cfg.ActiveConnection()
	err := cfg.deleteProfile(0, func(ref string) bool {
		if ref != client.Keyring {
			t.Fatal("wrong keyring item selected")
		}
		return false
	})
	if err == nil || cfg.ActiveConnection() == nil || *cfg.ActiveConnection() != client {
		t.Fatal("failed deletion must retain the selected profile")
	}
	saved, err := Load()
	if err != nil || saved.ActiveConnection() == nil || *saved.ActiveConnection() != client {
		t.Fatal("failed deletion must restore the saved profile")
	}
}

func TestKeyringRejectsForeignAndCorruptItems(t *testing.T) {
	isolateKeyring(t)
	cfg := &Config{}
	c := Connection{Name: "client", Keyring: "dsn-" + strings.Repeat("a", 32)}
	cfg.AddConnection(c)
	for _, value := range []string{dummyDSN, "", c.secretPrefix() + "never_print", c.secretPrefix() + dummyDSN + "\nextra"} {
		if err := keyring.Set(keyringService, c.Keyring, value); err != nil {
			t.Fatal(err)
		}
		if dsn, err := c.ResolveDSN(); dsn != "" || !errors.Is(err, errInvalidSecret) {
			t.Error("unexpected value accepted as a lazydb entry")
		}
		if err := cfg.DeleteProfile(0); !errors.Is(err, errInvalidSecret) {
			t.Error("removal should refuse unverifiable ownership")
		}
		if got, err := keyring.Get(keyringService, c.Keyring); err != nil || got != value {
			t.Fatal("foreign item modified")
		}
	}
}

func TestCancelledProfileResolution(t *testing.T) {
	isolateKeyring(t)
	t.Setenv("DUMMY_URL", dummyDSN)
	cfg := &Config{}
	if err := cfg.AddKeyring("locked", false, dummyDSN); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for _, profile := range []Connection{cfg.Connections[0], {Name: "env", Env: "DUMMY_URL"}} {
		if dsn, err := profile.ResolveDSNContext(ctx); dsn != "" || !errors.Is(err, context.Canceled) {
			t.Fatal("cancelled request resolved credentials")
		}
		if dsn, err := profile.ResolveDSNContext(t.Context()); err != nil || dsn != dummyDSN {
			t.Fatal("subsequent request could not use its own context")
		}
	}
}
