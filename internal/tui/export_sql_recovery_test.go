package tui

import (
	"bytes"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/lealencar/lazydb/internal/config"
	"modernc.org/sqlite"
)

// Register once for the process. Each test owns its gate across the
// interactive connection, the read-only export and a fresh connection.
var rerunGates sync.Map // test name -> func() error

func init() {
	sqlite.MustRegisterScalarFunction("lazydb_rerun_gate", 1, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
		gate, ok := rerunGates.Load(args[0])
		if !ok {
			return nil, errors.New("unknown rerun gate")
		}
		return "private_value", gate.(func() error)()
	})
}

func TestSQLExportRecovery(t *testing.T) {
	for _, mode := range []string{"cancel", "driver"} {
		t.Run(mode, func(t *testing.T) {
			home := t.TempDir()
			for _, key := range []string{"HOME", "XDG_CONFIG_HOME", "APPDATA", "USERPROFILE"} {
				t.Setenv(key, home)
			}
			m, dispatch, _ := sqlExportApp(t)
			key := bookmarkKeys(m, dispatch)
			dispatch(startSQL(t, m, "SELECT 'other' AS label"))
			other, otherResult := m.workspace, m.queryeditor.Results()
			m.queryeditor.SetQuery("other draft")

			// Both tabs point to the same file. Only the second owns the
			// reviewed client profile and the two drafts under test.
			t.Setenv("RERUN_TEST_URL", m.dsn)
			m.cfg.Connections = []config.Connection{{Name: "reader", Env: "RERUN_TEST_URL", Production: true}}
			m.cfg.Clients = []config.Client{{Name: "north", Profiles: []string{"reader"}}}
			dispatch(m.openProfile(m.cfg.Connections[0]))
			t.Setenv("RERUN_TEST_URL", "") // F12 must keep the resolved target.
			key(":", "SELECT 'São Paulo'", controlKey('b'), "a")
			origin, active, sibling := m.workspace, m.sqlBuffer, m.buffers[0]
			target := m.reportTarget()
			stmt := fmt.Sprintf(`SELECT CASE WHEN id=257 THEN lazydb_rerun_gate('%s') ELSE label END AS email, city FROM items ORDER BY id`, t.Name())
			draft := "SELECT '東京';\n" + stmt
			m.queryeditor.SetQuery(draft)
			path := filepath.Join(t.TempDir(), "顧客.json")
			var reads atomic.Int32
			reached, resume := make(chan struct{}), make(chan struct{})
			release := sync.OnceFunc(func() { close(resume) })
			defer release()
			rerunGates.Store(t.Name(), func() error {
				// The first read builds the grid. Hold the rerun inside
				// Next until the UI has accepted progress and switched tabs.
				if reads.Add(1) == 2 {
					close(reached)
					<-resume
					if mode == "driver" {
						return errors.New("private_value password=private_password")
					}
				}
				return nil
			})
			defer rerunGates.Delete(t.Name())

			review := func() {
				t.Helper()
				key(tea.KeyF6)
				if m.dialog == nil || m.dialog.mode != runDialog || m.dialog.sql != stmt {
					t.Fatal("lost the selected statement or production confirmation")
				}
				key(controlKey('y'))
				reviewSQLExport(t, m, path)
				key("a") // Accept the email mask for this file only.
				if !m.dialog.export.masked[0] || m.dialog.export.rerun.sql != stmt || !m.dialog.export.rerun.target.production {
					t.Fatal("wrong SQL, guard or mask in rerun review")
				}
			}
			review()
			grid := m.queryeditor.Results()
			cmds := step(m, controlKey('y'))().(tea.BatchMsg)
			done := runAsync(cmds[0])
			select {
			case <-reached:
			case <-done:
				t.Fatal("rerun finished before reaching the first batch")
			case <-time.After(10 * time.Second):
				t.Fatal("rerun did not reach the gate")
			}
			var progress tea.Msg
			select {
			case progress = <-runAsync(cmds[1]):
			case <-time.After(10 * time.Second):
				t.Fatal("no progress while the cursor was paused")
			}
			next := step(m, progress)
			if next == nil {
				t.Fatal("missing progress listener")
			}
			checkExportFrames(t, m, "256 rows written", "ctrl+x cancel")
			// The first email is NULL. All other values must be masked
			// before any bytes become visible, even in the partial file.
			partial, err := os.ReadFile(path)
			if err != nil || bytes.Count(partial, []byte("[REDACTED]")) != 255 || bytes.Contains(partial, []byte("private")) {
				t.Fatal("unexpected first batch or unmasked value", err)
			}
			if mode == "cancel" {
				key(controlKey('x'))
				if step(m, progress) != nil || m.dialog.lines[0] != "Cancelling…" {
					t.Fatal("stale progress replaced cancellation")
				}
			}
			key(controlKey('b'), "p")
			release()
			var end tea.Msg
			select {
			case end = <-done:
			case <-time.After(10 * time.Second):
				t.Fatal("cursor did not stop")
			}
			if step(m, end) != nil || step(m, progress) != nil || next() != nil || m.workspace != other || m.dialog != nil ||
				m.running != 0 || m.failed != 0 || m.queryeditor.SQL() != "other draft" || m.queryeditor.Results() != otherResult {
				t.Fatal("interruption scheduled more work or changed the foreground tab")
			}
			noReportFiles(t, path)
			m.activate(1)
			if m.running != 0 || m.dialog == nil || strings.Contains(strings.Join(m.dialog.lines, " "), "private") ||
				m.queryeditor.Results() != grid || m.queryeditor.ResultSQL() != stmt || m.reportTarget() != target {
				t.Fatal("interruption exposed data or changed the reviewed result or target")
			}
			if mode == "cancel" {
				if m.dialog.title != "Export cancelled" || m.failed != 0 {
					t.Fatal("stale activity after cancellation")
				}
			} else if m.failed != exportWork || m.dialog.lines[0] != errSQLRerun.Error() {
				t.Fatal("expected a redacted rerun failure")
			}
			// Test both ownership boundaries. A new dialog in the same
			// session and a new session in the same tab reject old replies.
			checkStale := func() {
				t.Helper()
				current, activity := m.dialog, m.tabActivity
				lines := slices.Clone(current.lines)
				for _, stale := range []tea.Msg{progress, end} {
					if step(m, stale) != nil || m.dialog != current || !slices.Equal(current.lines, lines) || m.tabActivity != activity {
						t.Fatal("old callback affected the next export")
					}
				}
			}
			key(tea.KeyEscape)
			reviewSQLExport(t, m, path)
			checkStale()
			key(tea.KeyEscape, tea.KeyF12)
			if origin.session.Err() == nil || m.pool == nil || m.pool == target.pool || m.targetKey() != target.route ||
				m.clientName != "north" || m.profileName != "reader" || !m.production || m.activePanel != panelQuery ||
				len(m.buffers) != 2 || m.sqlBuffer != active || m.buffers[0] != sibling || sibling.queryeditor.SQL() != "SELECT 'São Paulo'" ||
				sibling.queryeditor.Results() != nil || m.queryeditor.SQL() != draft || m.queryeditor.Results() != nil ||
				m.dialog != nil || m.running != 0 || reads.Load() != 2 {
				t.Fatal("reconnect replayed SQL, retained results or lost scope, focus or drafts")
			}
			noReportFiles(t, path)
			review()
			save := step(m, controlKey('y'))
			if m.running != exportWork || m.failed != 0 || reads.Load() != 3 {
				t.Fatal("retry did not wait for explicit approval")
			}
			checkStale()
			dispatch(save)
			data, err := os.ReadFile(path)
			if err != nil || !json.Valid(data) || bytes.Count(data, []byte("[REDACTED]")) != 1024 || bytes.Contains(data, []byte("private")) ||
				m.dialog.title != "Export complete" || !strings.Contains(m.dialog.lines[0], "1025 rows (complete rerun)") ||
				m.running != 0 || m.failed != 0 || reads.Load() != 4 {
				t.Fatal("explicit retry did not produce a single complete masked file", err)
			}
		})
	}
}
