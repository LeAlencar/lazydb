package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/lealencar/lazydb/internal/db"
)

// Start the real F5 path but let the test decide when Bubble Tea delivers
// each reply. The second command in the batch starts the editor spinner.
func startSQL(t *testing.T, m *Model, statement string) tea.Cmd {
	t.Helper()
	m.queryeditor.SetQuery(statement)
	submit := step(m, tea.KeyPressMsg{Code: tea.KeyF5})
	if submit == nil {
		t.Fatal("query did not start")
	}
	run := step(m, submit())
	return run().(tea.BatchMsg)[0]
}

func TestProgressiveWorkspace(t *testing.T) {
	m, _ := demoApp(t)
	typeText(m, ":")
	const stmt = `WITH RECURSIVE ns(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM ns WHERE i<1001)
SELECT i, 'row-' || i FROM ns`
	run := startSQL(t, m, stmt)
	if data, _ := m.queryeditor.SelectedResult(); data != nil {
		t.Fatal("old results visible during a new run")
	}
	next := step(m, run())
	for _, size := range [][2]int{{32, 12}, {68, 22}, {80, 24}, {120, 40}} {
		screen := checkFrame(t, m, size[0], size[1])
		for _, want := range []string{"1 row", "partial", "row-1", "ctrl+x", "ctrl+o"} {
			if !strings.Contains(screen, want) {
				t.Fatalf("missing %q in partial view:\n%s", want, screen)
			}
		}
	}
	if next == nil || m.queryeditor.Results() != nil || m.cancelQuery == nil || m.demoResults {
		t.Fatal("first batch treated as complete")
	}
	entries, _ := m.paletteSource()
	for _, e := range entries {
		if e.action == "results" {
			t.Fatal("partial result offered for export")
		}
	}
	if step(m, tea.KeyPressMsg{Code: tea.KeyF5}) != nil {
		t.Fatal("started a second query")
	}
	step(m, controlKey('o'))
	step(m, tea.KeyPressMsg{Code: tea.KeyRight})
	first, _, _ := m.queryeditor.SelectedCell()
	for next != nil {
		next = step(m, next())
	}
	got, row, col := m.queryeditor.SelectedCell()
	if m.cancelQuery != nil || !m.queryeditor.Browsing() || got == nil || got != first || got != m.queryeditor.Results() ||
		row != 0 || col != 1 || !got.Truncated || len(got.Rows) != 1000 || got.Rows[999][1] != "row-1000" {
		t.Fatal("completion replaced the selection or lost truncation")
	}
	view := ansi.Strip(m.View().Content)
	if strings.Contains(view, "partial") || !strings.Contains(view, "1000 rows shown · truncated") || m.queryeditor.SQL() != stmt {
		t.Fatal(view)
	}
}

func TestProgressiveCancelDropsDelayedBatchAndCompletion(t *testing.T) {
	m, _ := demoApp(t)
	typeText(m, ":")
	for _, stmt := range []string{"SELECT 'old'", "WITH RECURSIVE ns(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM ns WHERE i<300) SELECT i FROM ns"} {
		run := startSQL(t, m, stmt)
		next := step(m, run())
		delayed := next()
		step(m, controlKey('o'))
		step(m, controlKey('x'))
		if m.cancelQuery != nil || m.queryeditor.Browsing() || m.queryeditor.Results() != nil ||
			!strings.Contains(ansi.Strip(m.queryeditor.View()), "Query cancelled") {
			t.Fatal("cancel left an active query or stale rows")
		}
		run = startSQL(t, m, "SELECT 'fresh'")
		finish := step(m, run())
		if step(m, delayed) != nil || m.cancelQuery == nil {
			t.Fatal("delayed reply continued the cancelled run or ended its replacement")
		}
		step(m, finish())
		if r := m.queryeditor.Results(); r == nil || len(r.Rows) != 1 || r.Rows[0][0] != "fresh" {
			t.Fatal("delayed reply leaked into the new result")
		}
	}
}

func TestProgressiveErrorClearsProvisionalRows(t *testing.T) {
	m, _ := demoApp(t)
	typeText(m, ":")
	run := startSQL(t, m, "SELECT 1 UNION ALL SELECT abs(-9223372036854775808)")
	next := step(m, run())
	step(m, controlKey('o'))
	step(m, next())
	if r, _ := m.queryeditor.SelectedResult(); r != nil || m.queryeditor.Browsing() || m.cancelQuery != nil ||
		!m.statusbar.Failed() || !strings.Contains(ansi.Strip(m.queryeditor.View()), "Error: Query failed") {
		t.Fatal("late error treated as success")
	}
}

type slowQuery struct {
	db.Backend
	stall          bool
	calls, offered int
	stopped        error
}

func (*slowQuery) Close()           {}
func (*slowQuery) Database() string { return "fixture" }
func (*slowQuery) Driver() string   { return "sqlite" }

func (s *slowQuery) ExecuteBatches(ctx context.Context, _ string, emit func(*db.QueryResult) error) (*db.QueryResult, error) {
	s.calls++
	for i := range 1000 {
		s.offered++
		if err := emit(&db.QueryResult{Columns: []string{"value"}, Rows: [][]string{{fmt.Sprint(i)}}}); err != nil {
			s.stopped = err
			return nil, err
		}
		if s.stall {
			<-ctx.Done()
			s.stopped = ctx.Err()
			return nil, s.stopped
		}
	}
	return &db.QueryResult{Columns: []string{"value"}}, nil
}

func TestProgressiveStalledReader(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := testApp(t)
		pool := &slowQuery{stall: true}
		m.pool = pool
		m.showQuery = true
		m.focus(panelQuery)
		m.snapLayout()
		next := step(&m, startSQL(t, &m, "SELECT 1")())
		reply := make(chan tea.Msg, 1)
		go func() { reply <- next() }()
		synctest.Wait()
		time.Sleep(3 * time.Second)
		if !strings.Contains(m.statusbar.View(), "3.00s") {
			t.Fatal("elapsed time stopped between batches")
		}

		// The cursor is waiting for more data and the command is waiting
		// for the reader. Editing, switching tabs and cancelling still work.
		typeText(&m, " + 2")
		m.addWorkspace("other")
		defer m.Close()
		if m.cancelQuery != nil || m.queryeditor.SQL() != "" {
			t.Fatal("another workspace inherited the in-flight query")
		}
		m.activate(0)
		if m.queryeditor.SQL() != "SELECT 1 + 2" || m.cancelQuery == nil || len(reply) != 0 {
			t.Fatal("input stalled or query completed while driver was waiting")
		}
		step(&m, controlKey('x'))
		synctest.Wait()
		if !errors.Is(pool.stopped, context.Canceled) || len(reply) != 1 || step(&m, <-reply) != nil {
			t.Fatal("cancellation failed to release both sides of the stream")
		}
	})
}

func TestProgressiveBackpressure(t *testing.T) {
	for _, stop := range []string{"cancel", "close", "timeout"} {
		t.Run(stop, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m := testApp(t)
				pool := &slowQuery{}
				m.pool = pool
				m.showQuery = true
				m.focus(panelQuery)
				m.snapLayout()
				run := startSQL(t, &m, "SELECT 1")
				next := step(&m, run())
				synctest.Wait()
				// No receiver until the next command. The producer should
				// be blocked offering exactly one more batch.
				if pool.calls != 1 || pool.offered != 2 {
					t.Fatalf("calls=%d batches=%d", pool.calls, pool.offered)
				}
				step(&m, controlKey('o'))
				if !m.queryeditor.Browsing() || !strings.Contains(ansi.Strip(m.View().Content), "partial") {
					t.Fatal("grid unresponsive while cursor open")
				}
				want := context.Canceled
				switch stop {
				case "cancel":
					step(&m, controlKey('x'))
				case "close":
					m.Close()
				case "timeout":
					time.Sleep(2 * time.Minute)
					want = context.DeadlineExceeded
				}
				synctest.Wait()
				if !errors.Is(pool.stopped, want) || pool.offered != 2 {
					t.Fatalf("blocked producer: stopped=%v offered=%d", pool.stopped, pool.offered)
				}
				if step(&m, next()) != nil || (stop == "timeout" && (!m.statusbar.Failed() || m.cancelQuery != nil)) {
					t.Fatal("stopped query continued or deadline was lost")
				}
			})
		})
	}
}
