package tui

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/lealencar/lazydb/internal/db"
)

func watchPress(m *watchModel, key rune) tea.Cmd {
	_, cmd := m.Update(tea.KeyPressMsg{Code: key})
	return cmd
}

func watchTestModel(t *testing.T, read func(context.Context) (*db.QueryResult, error)) *watchModel {
	t.Helper()
	m := NewWatch(t.Context(), "SELECT id, city FROM orders", []string{"id"}, time.Second, time.Minute, read)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 12})
	return m
}

func TestWatchSlowReadPauseAndCancel(t *testing.T) {
	running := make(chan context.Context, 1)
	done := make(chan tea.Msg, 1)
	m := watchTestModel(t, func(ctx context.Context) (*db.QueryResult, error) {
		running <- ctx
		<-ctx.Done()
		return nil, errors.New("private driver details")
	})
	start := watchPress(m, tea.KeyEnter)
	go func() { done <- start() }()
	ctx := <-running
	if _, ok := ctx.Deadline(); !ok {
		t.Fatal("missing per-read timeout")
	}
	for range 3 {
		if _, cmd := m.Update(watchDue{}); cmd != nil {
			t.Fatal("slow response allowed overlapping reads")
		}
	}
	if watchPress(m, 'p') != nil || ctx.Err() != context.Canceled || !m.paused {
		t.Fatal("pause did not cancel active read")
	}
	if watchPress(m, 'p') != nil || m.paused {
		t.Fatal("resume started a read before the canceled read returned")
	}
	_, wait := m.Update(<-done)
	if wait == nil || m.failure != "" || !m.last.IsZero() {
		t.Fatal("canceled response was accepted")
	}
	watchPress(m, 'p')
	if watchPress(m, 'p') != nil {
		t.Fatal("resume bypassed the pending delay")
	}
	watchPress(m, 'p')
	if _, cmd := m.Update(watchDue{}); cmd != nil {
		t.Fatal("refreshed while paused")
	}
	start = watchPress(m, 'p')
	if start == nil {
		t.Fatal("resume after the delay did not schedule a refresh")
	}
	go func() { done <- start() }()
	ctx = <-running
	if watchPress(m, 'q') == nil || ctx.Err() != context.Canceled {
		t.Fatal("quit left an active read")
	}
	<-done
}

func TestWatchRecoveryKeepsLastSuccess(t *testing.T) {
	var data *db.QueryResult
	var failure error
	m := watchTestModel(t, func(context.Context) (*db.QueryResult, error) { return data, failure })
	data = &db.QueryResult{Columns: []string{"id", "value"}, Rows: [][]string{{"1", "first"}}}
	m.Update(watchPress(m, tea.KeyEnter)())
	last := m.last
	if last.IsZero() {
		t.Fatal("no success timestamp")
	}
	for _, tc := range []struct {
		data *db.QueryResult
		err  error
		want string
	}{
		{nil, errors.New("private sql and credentials"), "Refresh failed"},
		{nil, context.DeadlineExceeded, "timed out"},
		{nil, ErrWatchSize, "too large"},
		{&db.QueryResult{Columns: []string{"private", "value"}}, nil, "missing column"},
		{&db.QueryResult{Columns: []string{"id", "id"}}, nil, "duplicate column"},
		{&db.QueryResult{Columns: []string{"id", "value"}, Rows: [][]string{{"private", "1"}, {"private", "2"}}}, nil, "duplicate key"},
	} {
		data, failure = tc.data, tc.err
		_, read := m.Update(watchDue{})
		_, wait := m.Update(read())
		view := ansi.Strip(m.View().Content)
		if wait == nil || m.last != last || strings.Contains(view, "private") || !strings.Contains(view, "first") || !strings.Contains(view, tc.want) || !strings.Contains(view, "Stale") {
			t.Fatalf("expected stale result and %q: %s", tc.want, view)
		}
	}
	data = &db.QueryResult{Columns: []string{"value", "id"}, Rows: [][]string{{"second", "1"}}}
	_, read := m.Update(watchDue{})
	m.Update(read())
	if m.failure != "" || m.last.Before(last) || m.grid.Data.Rows[0][2] != "~ \"second\" ← \"first\"" {
		t.Fatal("recovery did not compare against the last successful read")
	}
}

func TestWatchIncompleteComparisons(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	var data *db.QueryResult
	m := watchTestModel(t, func(context.Context) (*db.QueryResult, error) { return data, nil })
	data = &db.QueryResult{Columns: []string{"city"}}
	m.Update(watchPress(m, tea.KeyEnter)())
	if !m.last.IsZero() || !strings.Contains(m.failure, "key column") {
		t.Fatal("accepted missing initial key")
	}
	result := func(truncated bool, rows ...[]string) string {
		data = &db.QueryResult{Columns: []string{"id", "city"}, Rows: rows, Truncated: truncated}
		_, read := m.Update(watchDue{})
		m.Update(read())
		return m.View().Content
	}
	a, b, c := []string{"1", "東京"}, []string{"2", "Porto"}, []string{"3", "Belém"}
	if got := result(true, a, b); !strings.Contains(got, "Incomplete") || strings.Contains(got, "+ new") {
		t.Fatal(got)
	}
	got := result(true, c, []string{"1", "Oslo"})
	for _, want := range []string{"Incomplete", "2 unmatched", "? prev", "? now", "~ edit", "~ \"Oslo\" ← \"東京\""} {
		if !strings.Contains(got, want) || strings.Contains(got, "\x1b") || strings.Contains(got, "+ new") || strings.Contains(got, "- gone") {
			t.Fatalf("missing %q or incorrect classification: %s", want, got)
		}
	}
	if !m.grid.Highlight(1, 2) || m.grid.Highlight(1, 1) || m.grid.Highlight(0, 2) {
		t.Fatal("highlighted unchanged or uncertain values")
	}
	if got := result(false, b, c); !strings.Contains(got, "? now") || !strings.Contains(got, "- gone") || !strings.Contains(got, "Incomplete") {
		t.Fatal(got)
	}
	if got := result(false, a, b); !strings.Contains(got, "+ new") || !strings.Contains(got, "- gone") || strings.Contains(got, "Incomplete") {
		t.Fatal(got)
	}
	if !m.grid.Highlight(0, 1) || !m.grid.Highlight(0, 2) || m.grid.Highlight(1, 2) {
		t.Fatal("new values were not highlighted separately")
	}
	if got := result(false); !strings.Contains(got, "2 removed") || len(m.grid.Data.Rows) != 2 {
		t.Fatal(got)
	}
	if got := result(false); len(m.grid.Data.Rows) != 0 || strings.Contains(got, "- gone") {
		t.Fatal(got)
	}
}

func TestWatchContextStopsPendingDelay(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	m := NewWatch(ctx, "SELECT 1", []string{"id"}, time.Hour, time.Minute, nil)
	wait := m.wait()
	cancel()
	if wait() != nil || m.start() != nil {
		t.Fatal("canceled session scheduled another refresh")
	}
}
