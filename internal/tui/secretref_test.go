//go:build !windows

package tui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/secretref"
	"github.com/lealencar/lazydb/internal/sshtunnel"
)

const (
	firstURL = "postgres://reader:do_not_emit@database.invalid/db"
	nextURL  = "postgres://reader:do_not_emit2@database.invalid/db"
)

func secretFixture(t *testing.T) (*config.Config, string, string) {
	t.Helper()
	cfg, path := sessionFixture(t)
	cfg.ActiveConnIndex = -1
	cfg.Connections = []config.Connection{
		{Name: "reader", SecretRef: "op://work/acme/database_url", Production: true, SSH: &sshtunnel.Config{User: "user", Host: "jump.invalid"}},
		{Name: "other", SecretRef: "op://other/unused/url"},
	}
	dir, err := filepath.Abs("../secretref/testdata")
	if err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(t.TempDir(), "calls")
	t.Setenv("PATH", dir)
	t.Setenv("LAZYDB_FAKE_LOG", log)
	t.Setenv("LAZYDB_FAKE_REF", string(cfg.Connections[0].SecretRef))
	t.Setenv("LAZYDB_FAKE_MODE", "")
	t.Setenv("LAZYDB_FAKE_VALUE", firstURL)
	return cfg, log, path
}

func TestPalettePreviewDoesNotResolveProfile(t *testing.T) {
	cfg, log, _ := secretFixture(t)
	cfg.Clients = []config.Client{{Name: "North", Profiles: []string{"reader"}}}
	m, _ := plainApp(t, cfg, db.DemoDSN)
	origin := m.workspace
	m.showClients("North")
	if step(m, tea.KeyPressMsg{Code: tea.KeyEnter}) != nil {
		t.Fatal("browsing the client scheduled work")
	}
	checkCues(t, m, panelMain, "Preview", "PROD", "reader", "North", "Connect in a new tab")
	if view := checkFrame(t, m, 120, 24); strings.Contains(view, "op://") || strings.Contains(view, "do_not_emit") {
		t.Fatal("preview exposed a provider reference or URL")
	}
	step(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if _, err := os.Stat(log); !os.IsNotExist(err) || m.workspace != origin || len(m.tabs) != 1 {
		t.Fatal("preview read a secret or opened a tab")
	}
}

func TestSecretRefBrowser(t *testing.T) {
	cfg, log, path := secretFixture(t)
	checkSecretBrowser(t, cfg, log, path, firstURL, nextURL, func() { t.Setenv("LAZYDB_FAKE_VALUE", nextURL) })
}

func TestOPFieldsBrowser(t *testing.T) {
	cfg, log, path := secretFixture(t)
	c := &cfg.Connections[0]
	c.SecretRef = ""
	c.OPFields = secretref.OPFields{
		Item: "op://work/acme", Driver: "postgres", HostField: "host", DatabaseField: "database",
		UsernameField: "username", PasswordField: "password",
	}
	t.Setenv("LAZYDB_FAKE_REF", c.OPFields.Item)
	t.Setenv("LAZYDB_FAKE_HOST", "database.invalid")
	t.Setenv("LAZYDB_FAKE_USER", "reader")
	t.Setenv("LAZYDB_FAKE_DB", "db")
	t.Setenv("LAZYDB_FAKE_PASSWORD", "do_not_emit")
	checkSecretBrowser(t, cfg, log, path, "postgres://reader:do_not_emit@database.invalid:5432/db",
		"postgres://reader:do_not_emit2@database.invalid:5432/db", func() { t.Setenv("LAZYDB_FAKE_PASSWORD", "do_not_emit2") })
}

func checkSecretBrowser(t *testing.T, cfg *config.Config, log, path, firstURL, nextURL string, rotate func()) {
	t.Helper()
	m, dispatch := configuredApp(t, cfg, "")
	enter := step(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	connect := step(m, enter())
	if _, err := os.Stat(log); !os.IsNotExist(err) || m.cancelConnect == nil {
		t.Fatal("provider must wait for the connection command")
	}
	var opened []string
	m.open = func(_ context.Context, dsn string, readOnly bool, ssh *sshtunnel.Config) (db.Backend, error) {
		if readOnly || ssh != cfg.Connections[0].SSH {
			t.Error("changed SSH route or TUI mode")
		}
		opened = append(opened, dsn)
		return &countingCatalog{}, nil
	}
	// Cancel the queued request, then let a fresh attempt open the profile.
	step(m, controlKey('x'))
	dispatch(connect)
	if _, err := os.Stat(log); !os.IsNotExist(err) || m.pool != nil {
		t.Fatal("cancelled request performed a read")
	}
	f12 := tea.KeyPressMsg{Code: tea.KeyF12}
	dispatch(step(m, f12))
	if len(opened) != 1 || opened[0] != firstURL || m.dsn != "" || m.pool == nil || !m.production || m.profileName != "reader" {
		t.Fatal("lost profile settings or retained resolved URL")
	}
	firstKey := m.targetKey()
	typeText(m, ":")
	m.queryeditor.SetQuery("SELECT 1")
	dispatch(step(m, tea.KeyPressMsg{Code: tea.KeyF5}))
	if m.dialog == nil || m.dialog.mode != runDialog {
		t.Fatal("missing production confirmation")
	}
	step(m, tea.KeyPressMsg{Code: tea.KeyEsc})
	raw := saveAndRead(t, m, path)
	if firstKey == "" || !strings.Contains(raw, firstKey) || strings.Contains(raw, "do_not_emit") || strings.Contains(raw, "op://") {
		t.Fatal("unsafe or missing session target")
	}
	cfg.ActiveConnIndex = 1
	rotate()
	dispatch(step(m, f12))
	if len(opened) != 2 || opened[1] != nextURL || !m.production || m.targetKey() == firstKey || m.queryeditor.SQL() != "SELECT 1" {
		t.Fatal("reconnect reused stale credentials or changed tab ownership")
	}
	step(m, controlKey('b'))
	dispatch(step(m, tea.KeyPressMsg{Code: 'c'}))
	if len(opened) != 3 || opened[2] != nextURL || len(m.tabs) != 2 || !m.production || m.profileName != "reader" {
		t.Fatal("duplicate missed the reference or production guard")
	}
	t.Setenv("LAZYDB_FAKE_MODE", "denied")
	dispatch(step(m, f12))
	if len(opened) != 3 || m.pool != nil || m.dsn != "" {
		t.Fatal("denial used a stale connection")
	}
	t.Setenv("LAZYDB_FAKE_MODE", "")
	m.open = func(_ context.Context, dsn string, _ bool, _ *sshtunnel.Config) (db.Backend, error) {
		return nil, errors.New(dsn)
	}
	dispatch(step(m, f12))
	for _, width := range []int{32, 80, 120} {
		if view := checkFrame(t, m, width, 24); strings.Contains(view, "do_not_emit") || strings.Contains(view, "op://") {
			t.Fatal("credential in browser")
		}
	}
}

func TestSecretRefStartupAndRestore(t *testing.T) {
	cfg, log, path := secretFixture(t)
	cfg.ActiveConnIndex = 0
	m := NewWithDSN(cfg, "")
	defer m.Close()
	step(&m, tea.WindowSizeMsg{Width: 80, Height: 24})
	open := func(_ context.Context, dsn string, _ bool, _ *sshtunnel.Config) (db.Backend, error) {
		if dsn != firstURL {
			t.Error("opened changed target")
		}
		return &countingCatalog{}, nil
	}
	m.open = open
	init := m.Init()
	if _, err := os.Stat(log); !os.IsNotExist(err) {
		t.Fatal("startup blocked on the provider")
	}
	for _, msg := range tabReplies(init) {
		step(&m, msg)
	}
	if m.pool == nil || !m.production || m.dsn != "" {
		t.Fatal("explicit profile did not connect")
	}
	m.sessionPath = path
	m.queryeditor.SetQuery("SELECT 1")
	saved := saveAndRead(t, &m, path)
	for _, changed := range []bool{false, true} {
		if changed {
			t.Setenv("LAZYDB_FAKE_VALUE", nextURL)
		}
		before, _ := os.ReadFile(log)
		next, dispatch := configuredApp(t, cfg, "")
		next.open = open
		after, _ := os.ReadFile(log)
		if next.dialog == nil || next.dialog.mode != restoreDialog || string(before) != string(after) {
			t.Fatal("provider contacted before session approval")
		}
		dispatch(step(next, controlKey('y')))
		if len(next.tabs) != 1 || !next.production || next.dsn != "" {
			t.Fatal("invalid restore state")
		}
		if changed {
			if next.pool != nil || next.queryeditor.SQL() != "" || saveAndRead(t, next, path) != saved {
				t.Fatal("restored private state on changed target")
			}
		} else if next.pool == nil || next.queryeditor.SQL() != "SELECT 1" {
			t.Fatal("same target did not restore")
		}
	}
}

func TestHomeDefersProviderUntilSelected(t *testing.T) {
	cfg, log, _ := secretFixture(t)
	cfg.Home, cfg.Session.Enabled, cfg.ActiveConnIndex = true, false, 0
	m, drive := configuredApp(t, cfg, "")
	if m.home == nil || m.hasTarget() || m.cancelConnect != nil {
		t.Fatal("startup selected the remembered profile")
	}
	for _, width := range []int{32, 80, 144} {
		view := checkFrame(t, m, width, 12)
		if !strings.Contains(view, "PROD reader") || !strings.Contains(view, "SSH") ||
			strings.Contains(view, "op://") || strings.Contains(view, "jump.invalid") {
			t.Fatal(view)
		}
	}
	for range 4 {
		drive(step(m, tea.KeyPressMsg{Code: tea.KeyTab}))
	}
	cmd := step(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.cancelConnect == nil || !m.production || m.profileName != "reader" || m.home != nil {
		t.Fatal("selection did not start the normal guarded connection")
	}
	step(m, controlKey('x'))
	drive(cmd)
	if _, err := os.Stat(log); !os.IsNotExist(err) || m.pool != nil {
		t.Fatal("browsing or cancelling read a provider")
	}
}
