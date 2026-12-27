package tui

import (
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/sshtunnel"
)

// Embed the synthetic catalog so reconnect goes through the normal schema
// load. Record every SQL call, including attempts to replay a failed write.
type recoveryDB struct {
	countingCatalog
	calls   []string
	execute func(context.Context, func(*db.QueryResult) error) (*db.QueryResult, error)
	closed  int
	gate    <-chan struct{}
}

func (b *recoveryDB) Close() {
	if b.gate != nil {
		<-b.gate
	}
	b.closed++
}

func (b *recoveryDB) ExecuteBatches(ctx context.Context, sql string, emit func(*db.QueryResult) error) (*db.QueryResult, error) {
	b.calls = append(b.calls, sql)
	if b.execute != nil {
		return b.execute(ctx, emit)
	}
	return recoveryRow("complete"), nil
}

func recoveryRow(value string) *db.QueryResult {
	return &db.QueryResult{Columns: []string{"value"}, Rows: [][]string{{value}}}
}

func runAsync(cmd tea.Cmd) <-chan tea.Msg {
	reply := make(chan tea.Msg, 1)
	go func() { reply <- cmd() }()
	return reply
}

func TestSlowSQLKeepsDraftAndNavigation(t *testing.T) {
	t.Setenv("LAZYDB_REDUCE_MOTION", "1")
	synctest.Test(t, func(t *testing.T) {
		m := testApp(t)
		pool := &recoveryDB{execute: func(ctx context.Context, _ func(*db.QueryResult) error) (*db.QueryResult, error) {
			select {
			case <-time.After(500 * time.Millisecond):
				return recoveryRow("origin result"), nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}}
		m.pool = pool
		origin := m.workspace
		m.addWorkspace("other")
		defer m.Close()
		m.queryeditor.SetQuery("other draft")
		m.activate(0)
		typeText(&m, ":")
		reply := runAsync(startSQL(t, &m, "SELECT 1"))
		synctest.Wait()
		typeText(&m, " + 2")
		step(&m, tea.KeyPressMsg{Code: tea.KeyTab})
		typeText(&m, "j")
		if sel, ok := m.sidebar.SelectedTable(); !ok || sel.Table != "customers" || m.activePanel != panelSidebar {
			t.Fatal("cannot navigate the Explorer while reading")
		}
		step(&m, controlKey('b'))
		typeText(&m, "n")
		time.Sleep(499 * time.Millisecond)
		synctest.Wait()
		if len(reply) != 0 || m.workspace == origin || origin.cancelQuery == nil {
			t.Fatal("query finished early or blocked tab navigation")
		}
		time.Sleep(time.Millisecond)
		synctest.Wait()
		if len(reply) != 1 || step(&m, <-reply) != nil || m.queryeditor.SQL() != "other draft" || m.queryeditor.Results() != nil {
			t.Fatal("delayed SQL did not settle in the background")
		}
		step(&m, controlKey('b'))
		typeText(&m, "p")
		if m.workspace != origin || m.activePanel != panelSidebar || m.queryeditor.SQL() != "SELECT 1 + 2" ||
			m.queryeditor.ResultSQL() != "SELECT 1" || !slices.Equal(pool.calls, []string{"SELECT 1"}) {
			t.Fatal("completion changed focus, replaced the edited draft or ran it again")
		}
	})
}

func TestDisconnectDuringProductionWrite(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("LAZYDB_REDUCE_MOTION", "1")
	synctest.Test(t, func(t *testing.T) {
		m := testApp(t)
		const write = "UPDATE orders SET amount = amount + 1 RETURNING amount"
		old := &recoveryDB{execute: func(ctx context.Context, emit func(*db.QueryResult) error) (*db.QueryResult, error) {
			if err := emit(recoveryRow("provisional")); err != nil {
				return nil, err
			}
			return nil, io.ErrUnexpectedEOF
		}}
		m.pool = old
		route := &sshtunnel.Config{User: "fixture", Host: "jump.invalid"}
		m.ssh, m.profileName, m.keyring, m.production = route, "original", true, true
		m.cfg.Connections = []config.Connection{{Name: "original", Driver: "sqlite", Database: "changed"}}
		fresh := &recoveryDB{}
		attempts := 0
		m.open = func(_ context.Context, dsn string, readOnly bool, ssh *sshtunnel.Config) (db.Backend, error) {
			attempts++
			if dsn != "unused" || ssh != route || readOnly {
				t.Error("reconnect changed target or SSH route")
			}
			return fresh, nil
		}
		typeText(&m, ":")
		m.queryeditor.SetQuery(write)
		f5, f12 := tea.KeyPressMsg{Code: tea.KeyF5}, tea.KeyPressMsg{Code: tea.KeyF12}
		step(&m, step(&m, f5)())
		if m.dialog == nil || m.dialog.mode != runDialog || m.dialog.sql != write || step(&m, f12) != nil || m.dialog == nil {
			t.Fatal("missing or bypassed production guard")
		}
		run := step(&m, controlKey('y'))().(tea.BatchMsg)[0]
		next := step(&m, run())
		if next == nil || !strings.Contains(ansi.Strip(m.View().Content), "provisional") || step(&m, f12) != nil || m.cancelQuery == nil {
			t.Fatal("reconnect interrupted an active write")
		}
		typeText(&m, " -- 東京")
		origin := m.workspace
		m.addWorkspace("other")
		defer func() { m.Close() }()
		m.queryeditor.SetQuery("other draft")
		if step(&m, next()) != nil || origin.cancelQuery != nil || origin.running != 0 || origin.failed != sqlWork ||
			m.failed != 0 || m.queryeditor.SQL() != "other draft" {
			t.Fatal("partial write scheduled a retry or stayed busy")
		}
		m.activate(0)
		for _, width := range []int{32, 80, 120} {
			view := checkFrame(t, &m, width, 24)
			if !strings.Contains(view, "unexpected EOF") || !strings.Contains(view, "F12 reconnect") || strings.Contains(view, "provisional") {
				t.Fatal(view)
			}
		}
		time.Sleep(3 * time.Minute)
		if attempts != 0 || !slices.Equal(old.calls, []string{write}) || m.queryeditor.Results() != nil {
			t.Fatal("unrequested retry or provisional data published")
		}

		step(&m, controlKey('k'))
		typeText(&m, "reconnect")
		connect := step(&m, tea.KeyPressMsg{Code: tea.KeyEnter})
		queued := step(&m, f5)() // Submitted offline, delivered after success.
		m.activate(1)
		load := step(&m, connect())
		for _, reply := range tabReplies(load) {
			if step(&m, reply) != nil {
				t.Fatal("reconnect scheduled more than the catalog")
			}
		}
		synctest.Wait()
		if m.current != 1 || m.pool != nil || m.queryeditor.SQL() != "other draft" || m.production {
			t.Fatal("reconnect changed the foreground tab")
		}
		m.activate(0)
		if step(&m, queued) != nil || m.dialog != nil || len(m.tabs) != 2 || m.pool != fresh || attempts != 1 ||
			old.closed != 1 || len(old.calls) != 1 || len(fresh.calls) != 0 || fresh.schemas != 1 || fresh.tables != 1 ||
			m.activePanel != panelQuery || !m.production || !m.keyring || m.profileName != "original" || m.running != 0 {
			t.Fatal("wrong target, ownership, cleanup or implicit execution")
		}
		typeText(&m, "!")
		want := write + " -- 東京!"
		if m.queryeditor.SQL() != want {
			t.Fatal("lost the unsaved draft or its cursor")
		}
		step(&m, step(&m, f5)())
		if m.dialog == nil || m.dialog.mode != runDialog || m.dialog.sql != want || len(fresh.calls) != 0 {
			t.Fatal("did not require fresh production confirmation")
		}
		run = step(&m, controlKey('y'))().(tea.BatchMsg)[0]
		step(&m, run())
		if !slices.Equal(fresh.calls, []string{want}) || m.queryeditor.ResultSQL() != want {
			t.Fatal("explicitly approved SQL did not run exactly once")
		}
	})
}

func TestReconnectAfterLostWriteAcknowledgement(t *testing.T) {
	cfg, _ := sessionFixture(t)
	cfg.Session = config.Session{}
	cfg.Connections[0].Production = true
	m, dispatch := configuredApp(t, cfg, "")
	typeText(m, ":")
	const write = "UPDATE Inventory SET Kind = Kind || '!' WHERE ID = 1"
	m.queryeditor.SetQuery(write)
	dispatch(step(m, tea.KeyPressMsg{Code: tea.KeyF5}))
	run := step(m, controlKey('y'))().(tea.BatchMsg)[0]
	// Execute the real SQLite change, but hold its acknowledgement until
	// after the user has cancelled and reconnected to the same tab.
	late := run()
	step(m, controlKey('x'))
	t.Setenv("SESSION_FIXTURE", db.DemoDSN)
	const check = "SELECT Kind FROM Inventory WHERE ID = 1"
	m.queryeditor.SetQuery(write + ";\n" + check)
	for range check {
		step(m, tea.KeyPressMsg{Code: tea.KeyLeft, Mod: tea.ModShift})
	}
	dispatch(step(m, tea.KeyPressMsg{Code: tea.KeyF12}))
	dispatch(step(m, late))
	if m.pool == nil || m.dsn == db.DemoDSN || m.dialog != nil || m.queryeditor.Results() != nil ||
		m.activePanel != panelQuery || m.queryeditor.SQL() != write+";\n"+check {
		t.Fatal("late acknowledgement changed the editor or reconnect followed the changed environment")
	}
	dispatch(step(m, tea.KeyPressMsg{Code: tea.KeyF6}))
	if m.dialog == nil || m.dialog.mode != runDialog || m.dialog.sql != check {
		t.Fatal("lost the text selection or production guard")
	}
	dispatch(step(m, controlKey('y')))
	if r := m.queryeditor.Results(); r == nil || len(r.Rows) != 1 || r.Rows[0][0] != "blue!" {
		t.Fatal("expected exactly one committed change in the original database")
	}
}

func TestReconnectAttemptLifetime(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("LAZYDB_REDUCE_MOTION", "1")
	for _, stop := range []string{"cancel", "timeout"} {
		t.Run(stop, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m := testApp(t)
				typeText(&m, ":")
				late, unclaimed, fresh := &recoveryDB{}, &recoveryDB{}, &recoveryDB{}
				attempts := 0
				var cause error
				m.open = func(ctx context.Context, _ string, _ bool, _ *sshtunnel.Config) (db.Backend, error) {
					attempts++
					switch attempts {
					case 1:
						<-ctx.Done()
						cause = ctx.Err()
						time.Sleep(500 * time.Millisecond)
						return late, nil
					case 2:
						return unclaimed, nil
					default:
						return fresh, nil
					}
				}
				f12 := tea.KeyPressMsg{Code: tea.KeyF12}
				reply := runAsync(step(&m, f12))
				synctest.Wait()
				typeText(&m, "SELECT 3")
				if step(&m, f12) != nil || !strings.Contains(checkFrame(t, &m, 32, 12), "ctrl+x cancel connection") {
					t.Fatal("duplicate connection or no cancellation hint")
				}
				time.Sleep(15*time.Second - time.Millisecond)
				synctest.Wait()
				if len(reply) != 0 || attempts != 1 {
					t.Fatal("attempt ended early or retried")
				}
				want := context.Canceled
				if stop == "timeout" {
					time.Sleep(time.Millisecond)
					want = context.DeadlineExceeded
				} else {
					step(&m, controlKey('x'))
				}
				synctest.Wait()
				if len(reply) != 1 || !errors.Is(cause, want) || step(&m, <-reply) != nil || m.running != 0 ||
					m.statusbar.Failed() != (stop == "timeout") || !strings.Contains(ansi.Strip(m.View().Content), "F12 reconnect") {
					t.Fatalf("attempt did not settle on %s: %s", stop, ansi.Strip(m.View().Content))
				}
				// Cancel a successful dial between command completion and delivery.
				stale := step(&m, f12)()
				step(&m, controlKey('x'))
				connect := step(&m, f12)
				load := step(&m, connect())
				for _, msg := range tabReplies(load) {
					step(&m, msg)
				}
				time.Sleep(time.Second)
				synctest.Wait()
				if late.closed != 1 || unclaimed.closed != 1 || fresh.closed != 0 || attempts != 3 || step(&m, stale) != nil ||
					m.pool != fresh || m.running != 0 || m.queryeditor.SQL() != "SELECT 3" || m.activePanel != panelQuery {
					t.Fatal("late connection replaced retry, leaked a pool or lost the draft")
				}
			})
		})
	}
}

func TestReconnectDropsQueuedWorkAndDemoStartup(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	m, dispatch := demoApp(t)
	m.relatedPreview = false
	old := m.workspace
	page := loadReplies(t, m, "customers", true)
	typeText(m, ":")
	submit := step(m, tea.KeyPressMsg{Code: tea.KeyF5})()
	dispatch(step(m, tea.KeyPressMsg{Code: tea.KeyF12}))
	for _, reply := range page {
		dispatch(step(m, reply))
	}
	dispatch(step(m, submit))
	if old.session.Err() == nil || m.activePanel != panelQuery || m.queryeditor.SQL() != db.DemoQuery ||
		m.queryeditor.Results() != nil || m.queryeditor.CanSwitchResults() || m.tableview.TableName() != "" ||
		m.running != 0 || m.pool == nil || len(m.sidebar.Schemas()) == 0 {
		t.Fatal("reconnect revived an old page, result or demo execution")
	}
}

func TestBoundedShutdownAcrossTabs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := testApp(t)
		gate := make(chan struct{})
		first, second := &recoveryDB{gate: gate}, &recoveryDB{gate: gate}
		m.pool = first
		m.addWorkspace("second")
		m.pool = second
		start := time.Now()
		m.Close()
		elapsed := time.Since(start)
		close(gate)
		synctest.Wait()
		if elapsed > 2*time.Second || first.closed != 1 || second.closed != 1 || m.tabs[0].session.Err() == nil || m.tabs[1].session.Err() == nil {
			t.Fatalf("shutdown took %s or left a session open", elapsed)
		}
	})
}
