package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/sshtunnel"
)

func TestHealthOfflineSelectionAndRefresh(t *testing.T) {
	cfg := &config.Config{ActiveConnIndex: -1, Connections: []config.Connection{
		{Name: "東京", Driver: "sqlite", Database: "/private/file.db", Production: true},
		{Name: "Café 👩‍💻", Env: "HEALTH_TEST_URL"},
		{Name: "/private/name", Env: "BAD"},
		{Name: "postgres://private", Env: "BAD"},
		{Name: "dup", Env: "BAD"}, {Name: "dup", Env: "OTHER"},
	}, Clients: []config.Client{{Name: "North", Profiles: []string{"東京"}, Aliases: config.ClientAliases{"prod": "東京"}}}}
	m, _ := plainApp(t, cfg, "")
	origin := m.workspace
	var pools []*recoveryDB
	t.Setenv("HEALTH_TEST_URL", "postgres://private@db.invalid/db")
	m.open = func(ctx context.Context, dsn string, readOnly bool, ssh *sshtunnel.Config) (db.Backend, error) {
		if _, ok := ctx.Deadline(); !ok || !readOnly || ssh != nil {
			t.Error("missing ping bounds or wrong connection mode")
		}
		if dsn == cfg.Connections[0].DSN() {
			pool := &recoveryDB{}
			pools = append(pools, pool)
			return pool, nil
		}
		return nil, errors.New("private diagnostic " + dsn)
	}
	key := func(code rune) tea.Cmd { return step(m, tea.KeyPressMsg{Code: code}) }
	offline := func(msg tea.Msg) {
		t.Helper()
		if step(m, msg) != nil {
			t.Fatal("unexpected background work")
		}
	}
	offline(controlKey('t'))
	offline(tea.KeyPressMsg{Code: tea.KeyEnter})
	checkCues(t, m, panelSidebar, "Connection health", "> [ ] PROD 東京", "unchecked", "space mark", "enter check 0")
	offline(tea.KeyPressMsg{Code: tea.KeyEnd})
	offline(tea.KeyPressMsg{Code: tea.KeySpace})
	offline(tea.KeyPressMsg{Code: tea.KeyPgUp})
	typeText(m, "North/prod")
	offline(tea.KeyPressMsg{Code: tea.KeySpace})
	if p := m.health.panel; len(p.visible) != 1 || p.selected != 1 || p.visible[0].name != "東京" {
		t.Fatal("alias did not identify exactly one saved profile")
	}
	offline(controlKey('u'))
	offline(tea.KeyPressMsg{Code: tea.KeyDown})
	offline(tea.KeyPressMsg{Code: tea.KeySpace})
	checkCues(t, m, panelSidebar, "[x] PROD 東京", "> [x] Café", "enter check 2")
	cmds := key(tea.KeyEnter)().(tea.BatchMsg)
	if len(cmds) != 2 || len(pools) != 0 || key(tea.KeyEnter) != nil {
		t.Fatal("unexpected checks before explicit commands or duplicate batch")
	}
	offline(cmds[1]())
	offline(cmds[0]())
	key(tea.KeyHome)
	p := m.health.panel
	if p.rows[0].lastOK.IsZero() || p.rows[1].state != "failed" || len(pools) != 1 || pools[0].closed != 1 || pools[0].schemas != 0 || len(pools[0].calls) != 0 {
		t.Fatal("ping did not isolate failures or close its backend")
	}
	checkCues(t, m, panelSidebar, "> [x] PROD 東京", "SQLite", "ok", "failed", "Last OK", "ms")
	for _, w := range []int{32, 68, 80, 144} {
		frame := checkFrame(t, m, w, 12)
		for _, secret := range []string{"private", "HEALTH_TEST_URL", "postgres://", "file.db"} {
			if strings.Contains(frame, secret) {
				t.Fatal("unsafe profile, path or driver message")
			}
		}
	}
	last := p.rows[0].lastOK
	offline(tea.KeyPressMsg{Code: tea.KeyEsc})
	if m.health.panel != nil || !m.connmanager.Active() || cfg.ActiveConnIndex != -1 || m.workspace != origin || len(m.tabs) != 1 {
		t.Fatal("health checks changed focus or opened a workspace")
	}
	offline(controlKey('t'))
	if m.health.panel.selected != 0 || !m.health.panel.rows[0].lastOK.Equal(last) {
		t.Fatal("visit lost session reading or selected a profile")
	}
	key(tea.KeySpace)
	late := key(tea.KeyEnter)()
	cfg.Connections[0].Database = "/private/other.db"
	offline(late)
	if m.health.panel.rows[0].state != "changed" {
		t.Fatal("accepted reply after profile change")
	}
	offline(controlKey('r'))
	if r := m.health.panel.rows[0]; r.state != "unchecked" || !r.lastOK.IsZero() || r.marked {
		t.Fatal("reset reused reading for a changed profile")
	}
}

func TestHealthPaletteFocus(t *testing.T) {
	m, _ := plainApp(t, &config.Config{}, db.DemoDSN)
	origin := m.workspace
	typeText(m, ":")
	m.queryeditor.SetQuery("private draft")
	step(m, controlKey('k'))
	typeText(m, "health")
	if cmd := step(m, tea.KeyPressMsg{Code: tea.KeyEnter}); cmd != nil || m.health.panel == nil || m.picker != nil {
		t.Fatal("palette did not open offline")
	}
	checkCues(t, m, panelQuery, "No saved profiles", "esc close")
	for _, msg := range []tea.Msg{tea.PasteMsg{Content: "private paste"}, tea.KeyPressMsg{Code: tea.KeyF5}, tea.KeyPressMsg{Code: tea.KeyF12}, tea.KeyPressMsg{Code: tea.KeyEsc}} {
		if step(m, msg) != nil {
			t.Fatal("panel passed input to workspace")
		}
	}
	if m.workspace != origin || m.activePanel != panelQuery || m.queryeditor.SQL() != "private draft" || m.health.panel != nil {
		t.Fatal("lost editor focus or draft")
	}
}

func TestHealthDelayedCancelledAndOutdated(t *testing.T) {
	t.Setenv("LAZYDB_REDUCE_MOTION", "1")
	synctest.Test(t, func(t *testing.T) {
		m := testApp(t)
		m.cfg.Connections = []config.Connection{{Name: "one", Driver: "sqlite", Database: "/private/data"}}
		m.showHealth()
		step(&m, tea.KeyPressMsg{Code: tea.KeySpace})
		r := m.health.panel.rows[0]
		pool := &recoveryDB{}
		m.open = func(context.Context, string, bool, *sshtunnel.Config) (db.Backend, error) {
			time.Sleep(250 * time.Millisecond)
			return pool, nil
		}
		enter := func() tea.Cmd { return step(&m, tea.KeyPressMsg{Code: tea.KeyEnter}) }
		reply := runAsync(enter())
		synctest.Wait()
		if len(reply) != 0 || r.state != "checking" {
			t.Fatal("blocked panel or missing pending marker")
		}
		step(&m, <-reply)
		if r.state != "ok" || r.elapsed != 250*time.Millisecond || r.lastOK.IsZero() || pool.closed != 1 {
			t.Fatal("delayed ping did not settle")
		}
		last := r.lastOK
		late := enter()()
		step(&m, controlKey('x'))
		if r.state != "cancelled" {
			t.Fatal("did not cancel outstanding check")
		}
		m.open = func(context.Context, string, bool, *sshtunnel.Config) (db.Backend, error) {
			return nil, errors.New("private diagnostic")
		}
		step(&m, enter()())
		step(&m, late)
		if r.state != "failed" || !r.lastOK.Equal(last) {
			t.Fatal("late reply replaced a retry or lost previous success")
		}
	})
}

func TestHealthBoundedEvenAfterTimeout(t *testing.T) {
	t.Setenv("LAZYDB_REDUCE_MOTION", "1")
	synctest.Test(t, func(t *testing.T) {
		m := testApp(t)
		for i := range healthConcurrency + 1 {
			m.cfg.Connections = append(m.cfg.Connections, config.Connection{Name: fmt.Sprintf("test-%d", i), Driver: "sqlite", Database: "/private/test.db"})
		}
		m.showHealth()
		for range m.cfg.Connections {
			step(&m, tea.KeyPressMsg{Code: tea.KeySpace})
			step(&m, tea.KeyPressMsg{Code: tea.KeyDown})
		}
		var calls atomic.Int32
		release := make(chan struct{})
		pools := make(chan *recoveryDB, healthConcurrency+1)
		m.open = func(context.Context, string, bool, *sshtunnel.Config) (db.Backend, error) {
			calls.Add(1)
			<-release
			pool := &recoveryDB{}
			pools <- pool
			return pool, nil
		}
		enter := tea.KeyPressMsg{Code: tea.KeyEnter}
		cmds := step(&m, enter)().(tea.BatchMsg)
		if len(cmds) != healthConcurrency || len(m.health.panel.queue) != 1 {
			t.Fatal("unbounded dispatch")
		}
		var pending []<-chan tea.Msg
		for _, cmd := range cmds {
			pending = append(pending, runAsync(cmd))
		}
		synctest.Wait()
		step(&m, controlKey('x'))
		for _, reply := range pending {
			if step(&m, <-reply) != nil {
				t.Fatal("cancelled batch continued")
			}
		}
		for _, r := range m.health.panel.rows {
			if r.state != "cancelled" {
				t.Fatal("queued or pending work still live")
			}
		}
		retry := step(&m, enter)().(tea.BatchMsg)[0]
		next := step(&m, retry())
		if next == nil || m.health.panel.rows[0].state != "timeout" || calls.Load() != healthConcurrency {
			t.Fatal("blocked workers allowed unlimited retries")
		}
		step(&m, tea.KeyPressMsg{Code: tea.KeyEsc})
		if step(&m, next()) != nil || m.health.panel != nil {
			t.Fatal("late result reopened panel")
		}
		close(release)
		synctest.Wait()
		if len(pools) != healthConcurrency || len(m.health.slots) != 0 {
			t.Fatal("workers leaked")
		}
		for range healthConcurrency {
			if (<-pools).closed != 1 {
				t.Fatal("late pool not closed")
			}
		}
	})
}
