package config_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/lealencar/lazydb/internal/config"
)

// sampleConn returns a fully populated Connection for use in tests.
func sampleConn() config.Connection {
	return config.Connection{
		Name:     "local",
		Host:     "localhost",
		Port:     5432,
		Database: "mydb",
		Username: "postgres",
		Password: "secret",
		SSLMode:  "disable",
	}
}

// TestRoundTrip verifies that a Config saved to disk can be loaded back
// with all fields intact.
func TestRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")

	original := &config.Config{}
	original.AddConnection(sampleConn())

	if err := config.SaveToPath(path, original); err != nil {
		t.Fatalf("SaveToPath: %v", err)
	}

	loaded, err := config.LoadFromPath(path)
	if err != nil {
		t.Fatalf("LoadFromPath: %v", err)
	}

	if len(loaded.Connections) != 1 {
		t.Fatalf("expected 1 connection, got %d", len(loaded.Connections))
	}

	got := loaded.Connections[0]
	want := sampleConn()

	if got.Name != want.Name {
		t.Errorf("Name: got %q, want %q", got.Name, want.Name)
	}
	if got.Host != want.Host {
		t.Errorf("Host: got %q, want %q", got.Host, want.Host)
	}
	if got.Port != want.Port {
		t.Errorf("Port: got %d, want %d", got.Port, want.Port)
	}
	if got.Database != want.Database {
		t.Errorf("Database: got %q, want %q", got.Database, want.Database)
	}
	if got.Username != want.Username {
		t.Errorf("Username: got %q, want %q", got.Username, want.Username)
	}
	if got.Password != want.Password {
		t.Errorf("Password: got %q, want %q", got.Password, want.Password)
	}
	if got.SSLMode != want.SSLMode {
		t.Errorf("SSLMode: got %q, want %q", got.SSLMode, want.SSLMode)
	}
}

// TestLoadMissingFile verifies that loading a non-existent path returns
// a zero Config (not an error).
func TestLoadMissingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "does-not-exist.json")

	cfg, err := config.LoadFromPath(path)
	if err != nil {
		t.Fatalf("expected no error for missing file, got: %v", err)
	}
	if len(cfg.Connections) != 0 {
		t.Errorf("expected empty connections, got %d", len(cfg.Connections))
	}
	if cfg.ActiveConnIndex != -1 {
		t.Errorf("expected ActiveConnIndex -1, got %d", cfg.ActiveConnIndex)
	}
}

// TestSaveCreatesDirectory verifies that SaveToPath creates parent directories
// that don't yet exist.
func TestSaveCreatesDirectory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "dir", "config.json")

	if err := config.SaveToPath(path, &config.Config{}); err != nil {
		t.Fatalf("SaveToPath: %v", err)
	}

	if _, err := os.Stat(path); err != nil {
		t.Errorf("expected file to exist at %s: %v", path, err)
	}
}

// TestActiveConnection verifies the ActiveConnection helper.
func TestActiveConnection(t *testing.T) {
	cfg := &config.Config{}

	// No connections yet.
	if cfg.ActiveConnection() != nil {
		t.Error("expected nil for empty config")
	}

	cfg.AddConnection(sampleConn())

	active := cfg.ActiveConnection()
	if active == nil {
		t.Fatal("expected active connection after AddConnection")
	}
	if active.Name != "local" {
		t.Errorf("Name: got %q, want %q", active.Name, "local")
	}
}

// TestAddAndRemoveConnection verifies connection list mutation helpers.
func TestAddAndRemoveConnection(t *testing.T) {
	cfg := &config.Config{}

	conn1 := sampleConn()
	conn2 := sampleConn()
	conn2.Name = "staging"
	conn2.Host = "staging.example.com"

	cfg.AddConnection(conn1)
	cfg.AddConnection(conn2)

	if len(cfg.Connections) != 2 {
		t.Fatalf("expected 2 connections, got %d", len(cfg.Connections))
	}
	// AddConnection sets active to the last added.
	if cfg.ActiveConnIndex != 1 {
		t.Errorf("expected active index 1, got %d", cfg.ActiveConnIndex)
	}

	// Remove index 0 (conn1); active was 1, should shift to 0.
	cfg.RemoveConnection(0)
	if len(cfg.Connections) != 1 {
		t.Fatalf("expected 1 connection after remove, got %d", len(cfg.Connections))
	}
	if cfg.ActiveConnIndex != 0 {
		t.Errorf("expected active index 0 after shift, got %d", cfg.ActiveConnIndex)
	}
	if cfg.Connections[0].Name != "staging" {
		t.Errorf("expected remaining connection to be 'staging', got %q", cfg.Connections[0].Name)
	}
}

// TestValidate verifies that Connection.Validate catches invalid fields.
func TestValidate(t *testing.T) {
	valid := sampleConn()
	if err := valid.Validate(); err != nil {
		t.Errorf("valid conn failed validation: %v", err)
	}

	cases := []struct {
		name   string
		mutate func(*config.Connection)
	}{
		{"missing name", func(c *config.Connection) { c.Name = "" }},
		{"missing host", func(c *config.Connection) { c.Host = "" }},
		{"port zero", func(c *config.Connection) { c.Port = 0 }},
		{"port too high", func(c *config.Connection) { c.Port = 99999 }},
		{"missing database", func(c *config.Connection) { c.Database = "" }},
		{"missing username", func(c *config.Connection) { c.Username = "" }},
		{"bad ssl_mode", func(c *config.Connection) { c.SSLMode = "invalid" }},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			conn := sampleConn()
			tc.mutate(&conn)
			if err := conn.Validate(); err == nil {
				t.Errorf("expected validation error for %q, got nil", tc.name)
			}
		})
	}
}

// TestDSN verifies the DSN format is correct.
func TestDSN(t *testing.T) {
	conn := sampleConn()
	want := "postgres://postgres:secret@localhost:5432/mydb?sslmode=disable"
	if got := conn.DSN(); got != want {
		t.Errorf("DSN:\n got  %q\n want %q", got, want)
	}
}

// TestFilePermissions verifies the config file is written with 0600 permissions
// (owner read/write only — protects stored passwords).
func TestFilePermissions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")

	if err := config.SaveToPath(path, &config.Config{}); err != nil {
		t.Fatalf("SaveToPath: %v", err)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}

	const want = 0o600
	if got := info.Mode().Perm(); got != want {
		t.Errorf("file permissions: got %o, want %o", got, want)
	}
}

func TestDSNEscapesCredentialsAndIPv6(t *testing.T) {
	c := sampleConn()
	c.Username, c.Password, c.Host, c.Database = "a:b", "p@ss/?#", "::1", "one two"
	if got, want := c.DSN(), "postgres://a%3Ab:p%40ss%2F%3F%23@[::1]:5432/one%20two?sslmode=disable"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}
