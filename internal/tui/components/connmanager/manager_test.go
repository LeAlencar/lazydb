package connmanager

import (
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/lealencar/lazydb/internal/config"
)

func sampleConn() config.Connection {
	return config.Connection{
		Name:     "test-db",
		Host:     "localhost",
		Port:     5432,
		Database: "testdb",
		Username: "user",
		Password: "pass",
		SSLMode:  "disable",
	}
}

func keyPress(r rune) tea.KeyPressMsg {
	return tea.KeyPressMsg{Code: r, Text: string(r)}
}

func specialKey(code rune) tea.KeyPressMsg {
	return tea.KeyPressMsg{Code: code}
}

func TestNewModelStartsInListView(t *testing.T) {
	cfg := &config.Config{}
	m := New(cfg)

	if m.view != viewList {
		t.Errorf("expected viewList, got %d", m.view)
	}
	if m.active {
		t.Error("expected model to be inactive by default")
	}
}

func TestSetActive(t *testing.T) {
	cfg := &config.Config{}
	m := New(cfg)

	m.SetActive(true)
	if !m.Active() {
		t.Error("expected model to be active after SetActive(true)")
	}

	m.SetActive(false)
	if m.Active() {
		t.Error("expected model to be inactive after SetActive(false)")
	}
}

func TestSetActiveResetsToListView(t *testing.T) {
	cfg := &config.Config{}
	m := New(cfg)
	m.view = viewForm

	m.SetActive(true)
	if m.view != viewList {
		t.Errorf("expected viewList after SetActive, got %d", m.view)
	}
}

func TestListShowsExistingConnections(t *testing.T) {
	cfg := &config.Config{
		Connections: []config.Connection{sampleConn()},
	}
	m := New(cfg)
	m.SetActive(true)

	view := m.View()
	if view == "" {
		t.Error("expected non-empty view when active with connections")
	}
}

func TestEmptyListShowsHint(t *testing.T) {
	cfg := &config.Config{}
	m := New(cfg)
	m.SetActive(true)

	view := m.View()
	if view == "" {
		t.Error("expected non-empty view")
	}
}

func TestInactiveViewIsEmpty(t *testing.T) {
	cfg := &config.Config{}
	m := New(cfg)

	view := m.View()
	if view != "" {
		t.Errorf("expected empty view when inactive, got %q", view)
	}
}

func TestPressAShowsForm(t *testing.T) {
	cfg := &config.Config{}
	m := New(cfg)
	m.SetActive(true)

	m, _ = m.Update(keyPress('a'))

	if m.view != viewForm {
		t.Errorf("expected viewForm after pressing 'a', got %d", m.view)
	}
}

func TestDeleteConnection(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	t.Setenv("AppData", t.TempDir())
	cfg := &config.Config{
		Connections: []config.Connection{sampleConn()},
	}
	m := New(cfg)
	m.SetActive(true)

	m, _ = m.Update(keyPress('d'))
	if len(m.cfg.Connections) != 1 {
		t.Fatal("d must wait for confirmation")
	}
	m, _ = m.Update(keyPress('y'))

	if len(m.cfg.Connections) != 0 {
		t.Errorf("expected 0 connections after delete, got %d", len(m.cfg.Connections))
	}
}

func TestEscFromFormReturnsToList(t *testing.T) {
	cfg := &config.Config{}
	m := New(cfg)
	m.SetActive(true)
	m.view = viewForm
	m.buildForm()

	m, _ = m.Update(specialKey(tea.KeyEscape))

	if m.view != viewList {
		t.Errorf("expected viewList after esc from form, got %d", m.view)
	}
}

func TestEscFromListWithConnectionsCancels(t *testing.T) {
	cfg := &config.Config{
		Connections: []config.Connection{sampleConn()},
	}
	m := New(cfg)
	m.SetActive(true)

	var cmd tea.Cmd
	m, cmd = m.Update(specialKey(tea.KeyEscape))

	if m.Active() {
		t.Error("expected model to be inactive after esc with existing connections")
	}
	if cmd == nil {
		t.Error("expected CancelledMsg command")
	}
}

func TestEscFromEmptyListDoesNotCancel(t *testing.T) {
	cfg := &config.Config{}
	m := New(cfg)
	m.SetActive(true)

	m, _ = m.Update(specialKey(tea.KeyEscape))

	if !m.Active() {
		t.Error("expected model to remain active when no connections and esc pressed")
	}
}

func TestConnItemInterface(t *testing.T) {
	c := sampleConn()
	item := connItem{conn: c}

	if item.Title() != "test-db" {
		t.Errorf("expected title 'test-db', got %q", item.Title())
	}
	if item.FilterValue() != "test-db" {
		t.Errorf("expected filter value 'test-db', got %q", item.FilterValue())
	}
	desc := item.Description()
	if desc == "" {
		t.Error("expected non-empty description")
	}
}

func TestUpdateWhenInactive(t *testing.T) {
	cfg := &config.Config{}
	m := New(cfg)

	m2, cmd := m.Update(keyPress('a'))
	if cmd != nil {
		t.Error("expected nil cmd when inactive")
	}
	if m2.view != viewList {
		t.Error("expected no state change when inactive")
	}
}
