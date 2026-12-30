//go:build !windows

package tui

import (
	"context"
	"os"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/sshtunnel"
)

func TestHealthExplicitSecretCheck(t *testing.T) {
	cfg, log, _ := secretFixture(t)
	cfg.Session.Enabled = false
	m, _ := plainApp(t, cfg, "")
	var opened int
	m.open = func(_ context.Context, dsn string, readOnly bool, ssh *sshtunnel.Config) (db.Backend, error) {
		opened++
		if dsn != firstURL || !readOnly || ssh == nil || *ssh != *cfg.Connections[0].SSH {
			t.Error("lost saved reference or SSH route")
		}
		return &recoveryDB{}, nil
	}
	step(m, controlKey('t'))
	step(m, tea.KeyPressMsg{Code: tea.KeySpace})
	checkCues(t, m, panelSidebar, "PROD", "unchecked")
	enter := tea.KeyPressMsg{Code: tea.KeyEnter}
	cmd := step(m, enter)
	step(m, controlKey('x'))
	step(m, cmd())
	if _, err := os.Stat(log); !os.IsNotExist(err) {
		t.Fatal("provider read without an active check")
	}
	step(m, step(m, enter)())
	t.Setenv("LAZYDB_FAKE_MODE", "locked")
	step(m, step(m, enter)())
	raw, err := os.ReadFile(log)
	if err != nil || strings.Count(string(raw), "read ") != 2 || strings.Contains(string(raw), "other") || opened != 1 || m.health.panel.rows[0].state != "failed" || m.health.panel.rows[0].lastOK.IsZero() {
		t.Fatal("did not isolate provider failure or reread the selected profile")
	}
	for _, width := range []int{32, 80, 144} {
		view := checkFrame(t, m, width, 12)
		for _, s := range []string{"op://", "do_not_emit", "jump.invalid", "postgres://", "diagnostic"} {
			if strings.Contains(view, s) {
				t.Fatal("provider data in health panel")
			}
		}
	}
}
