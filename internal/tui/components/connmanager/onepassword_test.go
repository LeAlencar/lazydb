package connmanager

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/opmeta"
)

func opForm(t *testing.T) Model {
	t.Helper()
	t.Setenv("PATH", t.TempDir())
	m := newForm(t, len(config.Engines)+1)
	m.data.servers["postgres"].password = "old_password"
	m, _ = m.Update(nil)
	m.SetSize(32, 12)
	if m.op == nil || m.CanManageClients() || strings.Contains(m.View(), "old_password") {
		t.Fatal("expected isolated 1Password source")
	}
	return m
}

func opFake(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX fake executable")
	}
	dir, err := filepath.Abs("../../../opmeta/testdata")
	if err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(t.TempDir(), "calls")
	t.Setenv("PATH", dir)
	t.Setenv("LAZYDB_FAKE_LOG", log)
	t.Setenv("LAZYDB_FAKE_MODE", "")
	return log
}

func TestOnePasswordManual(t *testing.T) {
	m := opForm(t)
	enter := specialKey(tea.KeyEnter)
	m, cmd := m.Update(enter)
	m, _ = m.Update(cmd())
	if !strings.Contains(m.View(), "op CLI not found") {
		t.Fatal("expected missing CLI guidance")
	}
	m, _ = m.Update(specialKey(tea.KeyF2))
	if !strings.Contains(m.View(), "op://vault/item/field") {
		t.Fatal("missing manual fallback")
	}
	for _, bad := range []string{
		"postgres://user:do_not_emit@host/db", "op://user:do_not_emit@host/item/url", "bw://item/password",
		"op://a/b", "op://a/b/url?attribute=otp", "op://a/b/c/d", "op://a/b/\x1bdo_not_emit", strings.Repeat("a", 4097),
	} {
		m, _ = m.Update(tea.PasteMsg{Content: bad})
		m, cmd = m.Update(enter)
		if cmd != nil || m.op.ref != "" || m.op.problem == "" || strings.Contains(m.View()+m.op.input, "do_not_emit") {
			t.Fatal("invalid fallback displayed, browsed or accepted")
		}
		m, _ = m.Update(tea.KeyPressMsg{Mod: tea.ModCtrl, Code: 'u'})
	}
	const ref = "op://Work team/Orders/url"
	for _, r := range ref + "x" {
		m, _ = m.Update(keyPress(r))
	}
	m, _ = m.Update(specialKey(tea.KeyBackspace))
	m, cmd = m.Update(enter)
	if cmd != nil || m.op.ref != ref || !strings.Contains(ansi.Strip(m.View()), ref) {
		t.Fatal("manual reference did not reach offline review")
	}
	m, cmd = m.Update(tea.KeyPressMsg{Mod: tea.ModCtrl, Code: 'y'})
	want := config.Connection{Name: "a", SecretRef: ref}
	if cmd == nil || cmd() != (ConnectionSavedMsg{Conn: want}) || m.Active() || m.op != nil {
		t.Fatal("unexpected manual save")
	}
	cfg, err := config.Load()
	if err != nil || len(cfg.Connections) != 1 || cfg.Connections[0] != want {
		t.Fatal("manual reference lost on disk")
	}
}

func TestOnePasswordBackAndStaleReply(t *testing.T) {
	m := opForm(t)
	enter := specialKey(tea.KeyEnter)
	back := tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift}
	m, _ = m.Update(enter)
	old := m.op.request
	m, _ = m.Update(back)
	m, _ = m.Update(enter)
	fresh := m.op.request
	m, _ = m.Update(opResult{request: old, choices: []opmeta.Choice{{ID: "stale", Label: "stale"}}})
	if old.Err() != context.Canceled || fresh == old || m.op.request != fresh || strings.Contains(m.View(), "stale") {
		t.Fatal("stale lookup replaced the current one")
	}
	m, _ = m.Update(specialKey(tea.KeyF2))
	if fresh.Err() != context.Canceled || m.op.request != nil || !m.op.manual {
		t.Fatal("manual fallback did not cancel lookup")
	}
	m, _ = m.Update(back)
	m, _ = m.Update(back)
	if m.view != viewForm || m.data.name != "a" || m.data.driver != opProfile || !strings.Contains(ansi.Strip(m.View()), "1Password") {
		t.Fatal("back lost the source or name")
	}
	m, _ = m.Update(specialKey(tea.KeyUp))
	if m.data.driver != envProfile {
		t.Fatal("back did not focus source selection")
	}
	m.form.NextGroup()
	m.data.env = "LAZYDB_TEST_OP_FALLBACK"
	t.Setenv(m.data.env, "postgres://user@host.invalid/db")
	if submit(t, m) != (config.Connection{Name: "a", Env: "LAZYDB_TEST_OP_FALLBACK"}) {
		t.Fatal("source change retained 1Password data")
	}
}

func TestOnePasswordReviewRechecksName(t *testing.T) {
	m := opForm(t)
	existing := config.Connection{Name: "a", Production: true, Env: "OTHER_DB"}
	m.cfg.Connections = []config.Connection{existing}
	m, _ = m.Update(tea.PasteMsg{Content: "op://work/orders/database_url"})
	m, _ = m.Update(specialKey(tea.KeyEnter))
	m, cmd := m.Update(tea.KeyPressMsg{Mod: tea.ModCtrl, Code: 'y'})
	if cmd != nil || !strings.Contains(m.View(), "Name already in use") || len(m.cfg.Connections) != 1 || m.cfg.Connections[0] != existing {
		t.Fatal("save replaced an existing production profile")
	}
	if cfg, err := config.Load(); err != nil || len(cfg.Connections) != 0 {
		t.Fatal("rejected save wrote a profile")
	}
}

func TestOnePasswordRetry(t *testing.T) {
	m := opForm(t)
	opFake(t)
	for mode, want := range map[string]string{"empty": "No choices", "locked": "sign-in", "broken": "invalid", "ambiguous": "ambiguous"} {
		t.Setenv("LAZYDB_FAKE_MODE", mode)
		var cmd tea.Cmd
		m, cmd = m.Update(specialKey(tea.KeyEnter))
		msg := cmd()
		m, _ = m.Update(msg)
		text := ansi.Strip(m.View())
		if !strings.Contains(text, want) || !strings.Contains(text, "enter retry") || !strings.Contains(text, "f2 manual") || strings.Contains(text+fmt.Sprint(msg, m.op), "do_not_emit") {
			t.Fatalf("%s: unsafe or missing guidance", mode)
		}
	}
	t.Setenv("LAZYDB_FAKE_MODE", "")
	m, cmd := m.Update(specialKey(tea.KeyEnter))
	msg := cmd()
	m, _ = m.Update(msg)
	if !strings.Contains(m.View(), "Home") || strings.Contains(fmt.Sprint(msg, m.op), "do_not_emit") {
		t.Fatal("unsafe or failed retry")
	}
}

func TestOnePasswordCancel(t *testing.T) {
	m := opForm(t)
	log := opFake(t)
	t.Setenv("LAZYDB_FAKE_MODE", "slow")
	m, cmd := m.Update(specialKey(tea.KeyEnter))
	done := make(chan tea.Msg, 1)
	go func() { done <- cmd() }()
	defer m.op.stop()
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
	m, _ = m.Update(specialKey(tea.KeyEsc))
	select {
	case reply := <-done:
		m, _ = m.Update(reply)
	case <-time.After(2 * time.Second):
		t.Fatal("lookup did not stop after cancellation")
	}
	if m.view != viewList || m.data != nil || m.op != nil || len(m.cfg.Connections) != 0 || m.err != "" {
		t.Fatal("cancel did not discard the picker")
	}
}
