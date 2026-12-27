package tui

import (
	"context"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/tui/components/sidebar"
)

// Drive the real page and delay commands independently of counts and indexes.
func tableRequests(m *Model, target sidebar.TableSelectedMsg) (tea.Cmd, tea.Cmd) {
	batch := step(m, target)().(tea.BatchMsg)
	return batch[0], batch[len(batch)-1]
}

func TestFastTableAndQueuedDelay(t *testing.T) {
	m, dispatch := demoApp(t)
	m.relatedPreview = false
	target := sidebar.TableSelectedMsg{Schema: "main", Table: "customers"}
	page, delay := tableRequests(m, target)
	result := page()
	frame := ansi.Strip(m.View().Content)
	if delay() != nil || strings.Contains(frame, "Loading") || strings.Contains(frame, "cancel load") {
		t.Fatal("completed request still scheduled a skeleton")
	}
	dispatch(step(m, result))
	if !m.tableview.DataActive() || m.cancelPage != nil {
		t.Fatal("fast page did not settle")
	}
	// A slow driver's response may be queued behind a user-requested refresh.
	page, delay = tableRequests(m, target)
	queued := delay()
	stale := page()
	next, _ := tableRequests(m, target)
	step(m, queued)
	step(m, stale)
	if !m.tableview.Loading() || strings.Contains(m.tableview.View(), "░") {
		t.Fatal("old timer or result reached a new request for the same table")
	}
	dispatch(step(m, next()))
	if !m.tableview.DataActive() {
		t.Fatal("stale response cancelled the replacement")
	}
}

func TestTableCancelAndRetry(t *testing.T) {
	m, dispatch := demoApp(t)
	m.relatedPreview = false
	page, delay := tableRequests(m, sidebar.TableSelectedMsg{Schema: "main", Table: "customers"})
	queued := page()
	query, cancel := context.WithCancel(m.session)
	m.cancelQuery = cancel
	step(m, controlKey('x'))
	if query.Err() == nil || !m.tableview.Loading() {
		t.Fatal("table cancellation intercepted a running SQL query")
	}
	step(m, controlKey('x'))
	step(m, queued)
	if delay() != nil || m.tableview.DataActive() || !strings.Contains(m.tableview.View(), "cancelled") {
		t.Fatal("late page replaced the cancelled view")
	}
	retry := step(m, tea.KeyPressMsg{Code: 'r'})
	dispatch(step(m, retry()))
	if !m.tableview.DataActive() || !strings.Contains(ansi.Strip(m.tableview.View()), "Marina") {
		t.Fatal("retry failed to restore the table")
	}
}

type stalledTable struct{ db.Backend }

func (*stalledTable) Close()           {}
func (*stalledTable) Database() string { return "fixture" }
func (*stalledTable) Driver() string   { return "sqlite" }
func (*stalledTable) DescribeTable(ctx context.Context, _, _ string) ([]db.ColumnInfo, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestSlowTableLifecycle(t *testing.T) {
	for _, stop := range []string{"cancel", "timeout", "close"} {
		t.Run(stop, func(t *testing.T) {
			t.Setenv("LAZYDB_REDUCE_MOTION", "1")
			synctest.Test(t, func(t *testing.T) {
				m := testApp(t)
				m.pool = &stalledTable{}
				origin := m.workspace
				page, delay := tableRequests(&m, sidebar.TableSelectedMsg{Schema: "public", Table: "orders"})
				result, reveal := make(chan tea.Msg, 1), make(chan tea.Msg, 1)
				go func() { result <- page() }()
				go func() { reveal <- delay() }()
				synctest.Wait()
				time.Sleep(tableLoadingDelay - time.Millisecond)
				if len(reveal) != 0 || strings.Contains(m.View().Content, "░") {
					t.Fatal("skeleton shown too early")
				}
				m.addWorkspace("other")
				defer m.workspace.close()
				time.Sleep(time.Millisecond)
				synctest.Wait()
				if len(reveal) != 1 {
					t.Fatal("missing delayed skeleton")
				}
				event := <-reveal
				if step(&m, event) != nil || origin.unread || m.tableview.Loading() || strings.Contains(m.View().Content, "░") {
					t.Fatal("timer repeated, marked a tab unread or leaked into the foreground")
				}
				m.activate(0)
				frame := m.View().Content
				time.Sleep(time.Second)
				if !strings.Contains(frame, "░") || !strings.Contains(frame, "Loading") || m.animating || m.View().Content != frame {
					t.Fatal("expected a stable reduced-motion skeleton")
				}
				switch stop {
				case "cancel":
					step(&m, controlKey('x'))
				case "timeout":
					time.Sleep(30 * time.Second)
				case "close":
					m.closeCurrent()
				}
				synctest.Wait()
				if len(result) != 1 || step(&m, <-result) != nil || step(&m, event) != nil {
					t.Fatal("page was not released or rescheduled work")
				}
				screen := ansi.Strip(m.View().Content)
				if m.tableview.Loading() || m.cancelPage != nil || strings.Contains(screen, "░") {
					t.Fatalf("loading did not end:\n%s", screen)
				}
				switch stop {
				case "cancel":
					if m.selection != nil || !strings.Contains(screen, "Table load cancelled") || m.statusbar.Failed() {
						t.Fatalf("failed to cancel selection:\n%s", screen)
					}
				case "timeout":
					if !m.statusbar.Failed() || !strings.Contains(screen, "deadline exceeded") {
						t.Fatalf("missing timeout:\n%s", screen)
					}
				case "close":
					if m.workspace == origin || strings.Contains(screen, "orders") {
						t.Fatalf("closed tab replied to another workspace:\n%s", screen)
					}
				}
			})
		})
	}
}
