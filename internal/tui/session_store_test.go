package tui

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/tui/components/tableview"
)

func TestSessionFilePrivacyAndRetention(t *testing.T) {
	path := filepath.Join(t.TempDir(), "new", "session.json")
	now := time.Now().UTC()
	s := savedSession{Version: sessionVersion, SavedAt: now, Tabs: []savedTab{{Profile: "fixture"}}}
	if got, err := readSession(path, now); err != nil || got != nil {
		t.Fatal("absent snapshot should not be an error")
	}
	if err := writeSession(path, s); err != nil {
		t.Fatal(err)
	}
	previous, err := os.Stat(path)
	if err != nil || runtime.GOOS != "windows" && previous.Mode().Perm() != 0600 {
		t.Fatal("expected a private snapshot")
	}
	if err := writeSession(path, s); err != nil {
		t.Fatal(err)
	}
	if next, err := os.Stat(path); err != nil || os.SameFile(previous, next) {
		t.Fatal("snapshot not replaced atomically")
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(path, 0644); err != nil {
			t.Fatal(err)
		}
		if _, err := readSession(path, now); err == nil || writeSession(path, s) == nil {
			t.Fatal("accepted non-private snapshot")
		}
		if err := os.Chmod(path, 0600); err != nil {
			t.Fatal(err)
		}
		link := path + ".link"
		if err := os.Symlink(path, link); err != nil {
			t.Fatal(err)
		}
		if _, err := readSession(link, now); err == nil || writeSession(link, s) == nil {
			t.Fatal("followed a symbolic link")
		}
	}
	if _, err := readSession(path, now.Add(-time.Hour)); err == nil {
		t.Fatal("loaded future session")
	}
	if got, err := readSession(path, now.Add(maxSessionAge)); err != nil || got != nil {
		t.Fatal("loaded expired session")
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("expired file not pruned")
	}
}

func TestSessionInvalidOrOversizedFile(t *testing.T) {
	cfg, path := sessionFixture(t)
	s := savedSession{Version: sessionVersion, SavedAt: time.Now(), Tabs: []savedTab{{Profile: "warehouse"}}}
	if err := writeSession(path, s); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	s.Tabs[0].Draft = strings.Repeat("a", maxSessionBytes)
	if writeSession(path, s) == nil {
		t.Fatal("wrote oversized session")
	}
	if after, err := os.ReadFile(path); err != nil || !bytes.Equal(after, before) {
		t.Fatal("failed save damaged previous session")
	}
	for _, data := range []string{
		"{", string(before) + "{}", strings.Replace(string(before), `"version":1`, `"version":2`, 1),
		strings.Replace(string(before), `"current":0`, `"current":1`, 1),
		strings.Replace(string(before), `"profile"`, `"dsn":"do_not_show","profile"`, 1),
		strings.Repeat(" ", maxSessionBytes) + string(before),
	} {
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		m := New(cfg)
		if m.dsn != "" || !m.connmanager.Active() || m.dialog != nil || m.sessionPath != "" || strings.Contains(m.connmanager.View(), "do_not_show") {
			t.Fatal("malformed session changed startup target or leaked text")
		}
		m.Close()
	}
}

func TestSessionAllowlist(t *testing.T) {
	profile := config.Connection{
		Name: "fixture", Username: "private-user", Password: "private-password",
		Host: "private-host", Port: 5432, Database: "private-db",
	}
	cfg := &config.Config{Session: config.Session{Enabled: true, Drafts: true, FilterValues: true}, Connections: []config.Connection{profile}}
	m := NewWithDSN(cfg, "")
	defer m.Close()
	m.sessionPath = filepath.Join(t.TempDir(), "session.json")
	m.queryeditor.SetQuery("SELECT 'private-password'")
	m.tableview.SetLoading("public", "orders")
	for _, f := range []db.Filter{
		{Column: "a", Value: "private-cell"},
		{Column: "a", Op: db.OpIn, Values: []string{"private-typed", "--password=private-option"}, UserInput: true},
		{Column: "a", Value: "private-password", UserInput: true},
		{Column: "a", Value: strings.Repeat("x", maxFilterBytes+1), UserInput: true},
		{Column: "a", Null: true, Value: "private-cell", UserInput: true},
	} {
		m.tableview.Begin(tableview.Bookmark{Query: db.TableQuery{Filters: []db.Filter{f}}, City: "private-city"}, true)
		if raw := saveAndRead(t, &m, m.sessionPath); strings.Contains(raw, "private-") || strings.Contains(raw, "filters") || strings.Contains(raw, "postgres") {
			t.Fatal("connection, row, oversized or sensitive filter data persisted")
		}
	}
	m.cfg.RemoveConnection(0)
	if err := m.SaveSession(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(m.sessionPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("deleted last profile left a session behind")
	}
}
