package tui

import (
	tea "charm.land/bubbletea/v2"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/tui/components/connmanager"
	"github.com/zalando/go-keyring"
	"os"
	"path/filepath"
	"testing"
)

func TestKeyringProductionAndUnavailableProfile(t *testing.T) {
	dir := t.TempDir()
	for _, key := range []string{"XDG_CONFIG_HOME", "HOME", "USERPROFILE", "APPDATA"} {
		t.Setenv(key, dir)
	}
	keyring.MockInit()
	t.Cleanup(keyring.MockRestore)
	path := filepath.Join(dir, "client.db")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{ActiveConnIndex: -1}
	if err := cfg.AddKeyring("client", true, config.SQLiteDSN(path)); err != nil {
		t.Fatal(err)
	}
	m, dispatch := configuredApp(t, cfg, "")
	if !m.production || !m.keyring || m.pool == nil {
		t.Fatal("missing keyring connection or production guard")
	}
	typeText(m, ":")
	const draft = "SELECT 2"
	m.queryeditor.SetQuery(draft)
	dispatch(step(m, tea.KeyPressMsg{Code: tea.KeyF5}))
	if m.dialog == nil || m.dialog.sql != "SELECT 2" || m.dialog.mode != runDialog {
		t.Fatalf("missing approval for current statement: %+v", m.dialog)
	}
	dispatch(step(m, controlKey('y')))
	if r := m.queryeditor.Results(); r == nil || len(r.Rows) != 1 || r.Rows[0][0] != "2" || m.queryeditor.SQL() != draft {
		t.Fatal("statement or draft changed")
	}
	profile := cfg.Connections[0]
	step(m, controlKey('b'))
	dispatch(step(m, tea.KeyPressMsg{Code: 'c'}))
	if !m.production || !m.keyring || len(m.tabs) != 2 {
		t.Fatal("duplicate should inherit guard")
	}
	keyring.MockInit()
	dispatch(step(m, connmanager.ConnectionSelectedMsg{Conn: profile}))
	if !m.connmanager.Active() || len(m.tabs) != 2 {
		t.Fatal("failed credential lookup should not open a tab")
	}
	n := New(cfg)
	defer n.Close()
	if !n.connmanager.Active() || n.dsn != "" {
		t.Fatal("unavailable keyring should open connections")
	}
}
