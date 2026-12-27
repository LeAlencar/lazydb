//go:build !windows

package tui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/sshtunnel"
	"github.com/lealencar/lazydb/internal/tui/components/connmanager"
)

func TestOnePasswordPicker(t *testing.T) {
	dir, err := filepath.Abs("../opmeta/testdata")
	if err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(t.TempDir(), "calls")
	t.Setenv("PATH", dir)
	t.Setenv("LAZYDB_FAKE_LOG", log)
	t.Setenv("LAZYDB_FAKE_MODE", "")
	cfg := &config.Config{ActiveConnIndex: -1}
	m, dispatch := plainApp(t, cfg, "")
	enter := tea.KeyPressMsg{Code: tea.KeyEnter}
	shiftTab := tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift}
	down := tea.KeyPressMsg{Code: tea.KeyDown}
	checkFrame(t, m, 32, 12)
	typeText(m, "aorders")
	step(m, huh.NextField())
	for range len(config.Engines) + 1 {
		step(m, down)
	}
	if !strings.Contains(checkFrame(t, m, 32, 12), "1Password") {
		t.Fatal("source not visible")
	}
	// Drive the select's next-field and next-group commands.
	next := step(m, enter)
	group := step(m, next())
	step(m, group())
	check := func(cues ...string) {
		t.Helper()
		checkCues(t, m, panelSidebar, append(cues, "shift+tab back", "esc cancel")...)
		if strings.Contains(m.View().Content, "do_not_emit") {
			t.Fatal("provider data escaped into the view")
		}
	}
	check("1Password", "enter browse vaults", "f2 manual op://")
	vaults := step(m, enter)
	check("Loading", "f2 manual")
	if _, err := os.Stat(log); !os.IsNotExist(err) || vaults == nil {
		t.Fatal("lookup must only run in the command")
	}
	step(m, vaults())
	check("> Home", "1/5")
	for range 4 {
		step(m, down)
	}
	check("> Archive", "5/5")
	typeText(m, "zzz")
	check("No matches")
	if step(m, enter) != nil {
		t.Fatal("empty filter selected a vault")
	}
	step(m, controlKey('u'))
	typeText(m, "東")
	check("> Work 東京", "1/1")
	load := func() {
		t.Helper()
		cmd := step(m, enter)
		if cmd == nil {
			t.Fatal("expected a lookup command")
		}
		step(m, cmd())
	}
	load()
	check("> Warehouse", "i1")
	step(m, down)
	check("> Warehouse", "i2", "2/2")
	load()
	check("> User", "URL field")
	step(m, shiftTab)
	check("> Warehouse", "i2", "2/2")
	load()
	typeText(m, "URL")
	check("> database_url", "f2", "1/1")
	step(m, enter)
	step(m, tea.KeyPressMsg{Code: tea.KeySpace})
	check("Review 1Password", "orders", "[x] Production", "ctrl+y save and connect")
	step(m, shiftTab)
	check("URL_", "> database_url")
	step(m, enter)
	if len(cfg.Connections) != 0 || m.pool != nil || m.cancelConnect != nil {
		t.Fatal("selection connected or saved before approval")
	}
	save := step(m, controlKey('y'))
	want := config.Connection{Name: "orders", Production: true, SecretRef: "op://v2/i2/f2"}
	if save == nil || m.connmanager.Active() || len(cfg.Connections) != 1 || cfg.Connections[0] != want {
		t.Fatal("expected only the public reference and production setting")
	}
	saved, err := config.Load()
	if err != nil || len(saved.Connections) != 1 || saved.Connections[0] != want {
		t.Fatal("wrong saved profile")
	}
	path, _ := config.Path()
	data, err := os.ReadFile(path)
	if err != nil || strings.Contains(string(data), "do_not_emit") || strings.Contains(string(data), "Warehouse") {
		t.Fatal("provider data persisted")
	}
	msg := save()
	if msg != (connmanager.ConnectionSavedMsg{Conn: want}) {
		t.Fatal("expected a saved connection")
	}
	m.open = func(_ context.Context, dsn string, _ bool, _ *sshtunnel.Config) (db.Backend, error) {
		if dsn != firstURL {
			t.Error("wrong resolved URL")
		}
		return &countingCatalog{}, nil
	}
	connect := step(m, msg)
	calls, err := os.ReadFile(log)
	if err != nil || string(calls) != "vault list --format=json\nitem list --vault v2 --format=json\n"+strings.Repeat("item get i2 --vault v2 --format=json\n", 2) {
		t.Fatal("unexpected provider calls before connecting")
	}
	// Use the separate resolver fixture for the connection itself.
	dir, err = filepath.Abs("../secretref/testdata")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	t.Setenv("LAZYDB_FAKE_REF", string(want.SecretRef))
	t.Setenv("LAZYDB_FAKE_VALUE", firstURL)
	dispatch(connect)
	if !m.production || m.pool == nil || m.dsn != "" || m.profileName != "orders" {
		t.Fatal("existing connection path lost production guard or retained URL")
	}
}
