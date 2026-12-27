package connmanager

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/zalando/go-keyring"
)

func TestLanding(t *testing.T) {
	m := New(&config.Config{})
	m.SetSize(32, 12)
	m.AllowCancel()
	m.SetActive(true)
	for _, label := range []string{"Add a connection", "Explore sample data", "Back to session", "Quit"} {
		if !strings.Contains(m.View(), label) {
			t.Errorf("missing %q on compact landing", label)
		}
	}
	demo, cmd := m.Update(keyPress('s'))
	if demo.Active() || cmd == nil || cmd() != (DemoMsg{}) || len(m.cfg.Connections) > 0 {
		t.Fatal("demo must close the manager without saving")
	}
	_, cmd = m.Update(keyPress('q'))
	if cmd == nil || cmd() != (tea.QuitMsg{}) {
		t.Error("q must quit")
	}
	_, cmd = m.Update(specialKey(tea.KeyEscape))
	if cmd == nil || cmd() != (CancelledMsg{}) {
		t.Error("esc must restore the session")
	}
}

func TestProfileDescriptions(t *testing.T) {
	t.Setenv("TEST_URL", "postgres://secret@example.com/db")
	for _, tc := range []struct {
		c    config.Connection
		want string
	}{
		{config.Connection{Env: "TEST_URL", Password: "secret"}, "Environment  ·  $TEST_URL"},
		{config.Connection{Keyring: "secret"}, "OS keyring"},
		{config.Connection{Driver: "sqlite", Database: "file.db"}, "SQLite  ·  file.db"},
		{sampleConn(), "PostgreSQL  ·  localhost:5432/testdb"},
	} {
		if got := (connItem{conn: tc.c}).Description(); got != tc.want {
			t.Errorf("wrong description for %s", tc.want)
		}
	}
}

func TestNameReservedByClientAlias(t *testing.T) {
	cfg := &config.Config{Clients: []config.Client{{Name: "acme", Profiles: []string{"live"}, Aliases: config.ClientAliases{"prod": "live"}}}}
	if validateName(cfg, " acme/prod ") == nil || validateName(cfg, "acme/legacy") != nil {
		t.Fatal("expected only the explicit alias to be reserved")
	}
}

func newForm(t *testing.T, index int) Model {
	t.Helper()
	keyring.MockInit()
	t.Cleanup(keyring.MockRestore)
	for _, key := range []string{"XDG_CONFIG_HOME", "HOME", "APPDATA", "USERPROFILE"} {
		t.Setenv(key, t.TempDir())
	}
	m := New(&config.Config{})
	m.SetSize(84, 30)
	m.SetActive(true)
	m, _ = m.Update(keyPress('a'))
	m, _ = m.Update(keyPress('a'))
	m, _ = m.Update(huh.NextField())
	for range index {
		m, _ = m.Update(specialKey(tea.KeyDown))
	}
	m.form.NextGroup()
	return m
}

func submit(t *testing.T, m Model) config.Connection {
	t.Helper()
	m.form.NextGroup()
	m, cmd := m.Update(nil)
	if cmd == nil || m.Active() || m.form != nil || m.data != nil {
		t.Fatalf("expected successful save, err %q", m.err)
	}
	msg, ok := cmd().(ConnectionSavedMsg)
	if !ok {
		t.Fatal("missing connection saved message")
	}
	saved, err := config.Load()
	if err != nil || len(saved.Connections) != 1 || msg.Conn != saved.Connections[0] {
		t.Fatal("saved connection must match the selected connection")
	}
	return msg.Conn
}

func TestEngineGroups(t *testing.T) {
	for i, engine := range config.Engines {
		t.Run(engine.Name, func(t *testing.T) {
			m := newForm(t, i)
			if m.data.driver != engine.ID {
				t.Fatalf("selected %q, want %q", m.data.driver, engine.ID)
			}
			view := ansi.Strip(m.View())
			if engine.ID == "sqlite" {
				if !strings.Contains(view, "SQLite file") || strings.Contains(view, "Password") {
					t.Fatalf("wrong fields\n%s", view)
				}
				t.Chdir(t.TempDir())
				if err := os.WriteFile("test.db", nil, 0600); err != nil {
					t.Fatal(err)
				}
				m.data.file = "test.db"
				m.data.servers["postgres"].password = "private"
				path, _ := filepath.Abs("test.db")
				if submit(t, m) != (config.Connection{Name: "a", Driver: "sqlite", Database: path}) {
					t.Error("expected only the absolute SQLite path")
				}
				return
			}
			if !strings.Contains(view, engine.Name+" host") || !strings.Contains(view, "OS keyring") {
				t.Fatalf("wrong fields\n%s", view)
			}
			if (engine.ID == "oracle") != strings.Contains(view, "Service name") {
				t.Error("expected a service name for Oracle only")
			}
			m, _ = m.Update(huh.NextField())
			m, _ = m.Update(huh.NextField())
			m, _ = m.Update(keyPress('d'))
			m, _ = m.Update(huh.NextField())
			m, _ = m.Update(keyPress('u'))
			m, _ = m.Update(huh.NextField())
			for _, r := range "private" {
				m, _ = m.Update(keyPress(r))
			}
			if strings.Contains(m.View(), "private") {
				t.Error("password rendered in form")
			}
			tls := ""
			if engine.ID != "oracle" {
				m, _ = m.Update(huh.NextField())
				tls = "verify-full"
				if !strings.Contains(m.View(), "TLS") {
					t.Error("expected TLS setting")
				}
			} else if strings.Contains(m.View(), "TLS") {
				t.Error("Oracle form should omit TLS")
			}
			c := submit(t, m)
			if c.Keyring == "" || c != (config.Connection{Name: "a", Keyring: c.Keyring}) {
				t.Fatal("server profile must contain only a name and reference")
			}
			want := config.Connection{Driver: engine.ID, Host: "localhost", Port: engine.Port, Database: "d", Username: "u", Password: "private", SSLMode: tls}
			if dsn, err := c.ResolveDSN(); err != nil || dsn != want.DSN() {
				t.Error("wrong keyring value")
			}
		})
	}
}

func TestEnvironmentProfile(t *testing.T) {
	m := newForm(t, len(config.Engines))
	t.Setenv("TEST_URL", "postgres://secret@example.com/db")
	if !strings.Contains(m.View(), "Only the name is saved") {
		t.Error("missing environment guidance")
	}
	m.data.env = "TEST_URL"
	m.data.servers["postgres"].password = "private"
	if submit(t, m) != (config.Connection{Name: "a", Env: "TEST_URL"}) {
		t.Error("expected only a reference to TEST_URL")
	}
}

func TestFormFitsWindow(t *testing.T) {
	for _, size := range [][2]int{{32, 12}, {48, 18}, {67, 21}, {68, 22}, {80, 24}, {120, 40}} {
		m := New(&config.Config{})
		m.SetSize(size[0], size[1])
		m.SetActive(true)
		m, _ = m.Update(keyPress('a'))
		m, _ = m.Update(keyPress('a'))
		m, _ = m.Update(huh.NextField())
		for i := range len(config.Engines) + 1 {
			if i > 0 {
				m, _ = m.Update(specialKey(tea.KeyDown))
			}
			view := m.View()
			if lipgloss.Width(view) > size[0] || lipgloss.Height(view) != size[1] {
				t.Errorf("form overflows %v", size)
			}
			label := "Environment variable"
			if i < len(config.Engines) {
				label = config.Engines[i].Name
			}
			if !strings.Contains(ansi.Strip(view), label) {
				t.Errorf("selected %s not visible at %v\n%s", label, size, ansi.Strip(view))
			}
		}
	}
}

func TestValidation(t *testing.T) {
	for _, f := range []string{"", t.TempDir(), filepath.Join(t.TempDir(), "private")} {
		if _, err := sqlitePath(f); err == nil || strings.Contains(err.Error(), "private") {
			t.Error("must reject invalid SQLite file without exposing it")
		}
	}
	for _, p := range []string{"0", "-1", "65536", "private"} {
		if _, err := portNumber(p); err == nil || strings.Contains(err.Error(), "private") {
			t.Error("must reject invalid port without exposing it")
		}
	}
	if err := validateName(&config.Config{Connections: []config.Connection{sampleConn()}}, " test-db "); err == nil {
		t.Error("duplicate name allowed")
	}
}

func TestBackFromIncompleteGroup(t *testing.T) {
	m := newForm(t, 1)
	m, _ = m.Update(specialKey(tea.KeyEnter))
	if len(m.form.Errors()) == 0 {
		t.Fatal("cannot submit an empty file path")
	}
	m, _ = m.Update(huh.PrevField())
	m.form.PrevGroup()
	m, _ = m.Update(specialKey(tea.KeyDown))
	m.form.NextGroup()
	if !strings.Contains(m.View(), "MySQL host") {
		t.Error("back must allow switching away from an incomplete SQLite profile")
	}
}

func TestTLSChoiceAndAbort(t *testing.T) {
	m := newForm(t, 0)
	for range 5 {
		m, _ = m.Update(huh.NextField())
	}
	m, _ = m.Update(specialKey(tea.KeyDown))
	if m.data.servers["postgres"].tls != "disable" {
		t.Error("expected TLS opt-out")
	}
	m, _ = m.Update(specialKey(tea.KeyEscape))
	if m.data != nil || m.form != nil || len(m.cfg.Connections) != 0 {
		t.Error("escape must discard the incomplete profile")
	}
}

func TestUnsetEnvironmentProfile(t *testing.T) {
	t.Setenv("LAZYDB_TEST_PROFILE", "")
	cfg := &config.Config{ActiveConnIndex: -1, Connections: []config.Connection{{Name: "local", Env: "LAZYDB_TEST_PROFILE"}}}
	m := New(cfg)
	m.SetActive(true)
	m, cmd := m.Update(specialKey(tea.KeyEnter))
	if cmd != nil || !m.Active() || cfg.ActiveConnIndex != -1 || !strings.Contains(m.View(), "Set this variable") {
		t.Fatal("missing variable must leave the manager open and selection unchanged")
	}
	t.Setenv("LAZYDB_TEST_PROFILE", "postgres://secret@example.com/db")
	if strings.Contains(m.View(), "secret") {
		t.Fatal("environment value must stay hidden")
	}
	m, cmd = m.Update(specialKey(tea.KeyEnter))
	if cmd == nil || m.Active() || cfg.ActiveConnIndex != 0 {
		t.Fatal("setting the variable must allow retry")
	}
}

func TestServerFormUnavailableKeyring(t *testing.T) {
	m := newForm(t, 0)
	keyring.MockInitWithError(os.ErrPermission)
	s := m.data.servers["postgres"]
	s.database, s.username, s.password = "sample", "dummy", "never_print"
	m.form.NextGroup()
	m, _ = m.Update(nil)
	if !m.Active() || m.view != viewForm || !strings.Contains(m.err, "keyring") || strings.Contains(m.View(), "never_print") {
		t.Fatal("expected a retryable error without disclosing the password")
	}
	if saved, err := config.Load(); err != nil || len(saved.Connections) != 0 || len(m.cfg.Connections) != 0 {
		t.Fatal("unavailable keyring must not fall back to inline credentials")
	}
	m, _ = m.Update(specialKey(tea.KeyEscape))
	if m.data != nil || m.form != nil {
		t.Fatal("cancelling must discard the password")
	}

	m = newForm(t, len(config.Engines))
	keyring.MockInitWithError(os.ErrPermission)
	t.Setenv("DUMMY_URL", "postgres://dummy@host.invalid/sample")
	m.data.env = "DUMMY_URL"
	if submit(t, m).Env != "DUMMY_URL" {
		t.Error("environment profiles must remain usable without a keyring")
	}
}

func TestKeyringManagerSelectionAndDeletion(t *testing.T) {
	m := newForm(t, 0)
	s := m.data.servers["postgres"]
	s.database, s.username, s.password = "sample", "dummy", "never_print"
	saved := submit(t, m)
	m.SetActive(true)
	if view := m.View(); !strings.Contains(view, "OS keyring") || strings.Contains(view, saved.Keyring) || strings.Contains(view, "never_print") {
		t.Fatal("manager must identify the source without exposing entry details")
	}
	m, cmd := m.Update(specialKey(tea.KeyEnter))
	if cmd == nil || cmd() != (ConnectionSelectedMsg{Conn: saved}) {
		t.Fatal("selection must pass only the saved profile")
	}
	m.SetActive(true)
	m.SetError("Cannot open keyring")
	if !strings.Contains(m.View(), "Cannot open keyring") {
		t.Fatal("could not show a connection error")
	}
	m, _ = m.Update(keyPress('d'))
	if !strings.Contains(m.View(), "keyring entry") {
		t.Fatal("confirmation must identify the affected keyring entry")
	}
	m, _ = m.Update(keyPress('n'))
	if _, err := saved.ResolveDSN(); err != nil {
		t.Fatal("cancelled removal lost the secret")
	}
	m, _ = m.Update(keyPress('d'))
	m, _ = m.Update(keyPress('y'))
	if _, err := saved.ResolveDSN(); err == nil || len(m.cfg.Connections) != 0 {
		t.Fatal("confirmed removal must delete the profile and secret")
	}
}
