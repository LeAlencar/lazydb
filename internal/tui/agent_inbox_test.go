//go:build linux || darwin

package tui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/lealencar/lazydb/internal/activity"
	"github.com/lealencar/lazydb/internal/approval"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
)

// Drive the real private socket without running a second Bubble Tea loop.
type agentFixture struct {
	*Model
	dir    string
	client *approval.Client
	key    func(...tea.Msg)
	wait   tea.Cmd
}

func newAgentFixture(t *testing.T) *agentFixture {
	t.Helper()
	dir, err := os.MkdirTemp("", "ldb-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	m, _ := plainApp(t, &config.Config{}, db.DemoDSN)
	f := &agentFixture{Model: m, dir: dir, key: bookmarkKeys(m, func(tea.Cmd) {})}
	f.key(":", controlKey('k'), "agent inbox")
	step(m, step(m, tea.KeyPressMsg{Code: tea.KeyEnter})())
	f.key("l", tea.PasteMsg{Content: dir})
	if m.inbox.listener != nil {
		t.Fatal("paste started a listener")
	}
	f.wait = step(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if f.wait == nil || m.inbox.listener == nil {
		t.Fatal("failed to start listener")
	}
	f.client, err = approval.NewClient(dir)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *agentFixture) event(t *testing.T, removed bool) *approval.Request {
	t.Helper()
	result := make(chan tea.Msg, 1)
	cmd := f.wait
	go func() { result <- cmd() }()
	select {
	case msg := <-result:
		e := msg.(agentEvent)
		if e.Request == nil || e.Removed != removed {
			t.Fatal("unexpected inbox event")
		}
		f.wait = step(f.Model, msg)
		return e.Request
	case <-time.After(4 * time.Second):
		t.Fatal("missing socket event")
		return nil
	}
}

func (f *agentFixture) send(ctx context.Context, op approval.Operation) <-chan bool {
	done := make(chan bool, 1)
	go func() { done <- f.client.Approve(ctx, op) }()
	return done
}

func agentDecision(t *testing.T, result <-chan bool, want bool) {
	t.Helper()
	select {
	case got := <-result:
		if got != want {
			t.Fatalf("approved=%t, want %t", got, want)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("missing decision")
	}
}

func TestAgentInboxConcurrentReview(t *testing.T) {
	f := newAgentFixture(t)
	m := f.Model
	m.queryeditor.SetQuery("SELECT 'unsaved'")
	m.production = true
	f.key(tea.KeyEscape)
	firstTab, listener := m.workspace, m.inbox.listener
	grantExpiry := time.Now().Add(time.Minute)
	op := approval.Operation{Tool: "propose_export", Profile: "private-reader", Environment: "PRODUCTION",
		SQL: "SELECT 'private-sql-東京\x1b[2J' AS email", Scope: "database-role", Directory: "/private-dir", Formats: []string{"csv"},
		Masks: []string{"email"}, Rows: 123, ResultBytes: 4096, FileBytes: 8192, CombinedBytes: 9999, ExpiresAt: &grantExpiry}
	one := f.send(t.Context(), op)
	r := f.event(t, false)
	private := func(view string) {
		t.Helper()
		for _, s := range []string{r.Nonce, r.Session, "private-", op.Scope, f.dir, "\x1b[2J"} {
			if strings.Contains(view, s) {
				t.Fatal("private details escaped the review")
			}
		}
	}
	for _, w := range []int{32, 96} {
		view := checkFrame(t, m, w, 20)
		private(view)
		if !strings.Contains(view, "Inbox 1") || !strings.Contains(view, "PROD") || m.activePanel != panelQuery || m.inbox.panel != nil {
			t.Fatal("arrival interrupted SQL or displaced the guard", view)
		}
	}
	f.key(controlKey('b'), "0p")
	private(checkFrame(t, m, 80, 24))
	f.key(tea.KeyEscape, tea.KeyEscape)
	m.addWorkspace("synthetic")
	f.key(controlKey('b'), "1", controlKey('k'), "inbox")
	private(m.View().Content)
	f.key(tea.KeyEnter, "l")
	if m.inbox.listener != listener || m.inbox.panel.directory != nil || m.workspace != firstTab {
		t.Fatal("reopening or switching tabs changed the listener")
	}
	checkCues(t, m, panelQuery, "Agent Inbox", "Listening", "Local", "propose_export", "v review")
	private(m.View().Content)
	f.key("va", tea.KeyEnter)
	if m.inbox.panel.detail == nil || m.inbox.panel.detail.Current() != r {
		t.Fatal("early approval before reading")
	}
	m.mouseEnabled = true
	f.key(controlKey('b'), "n", tea.MouseWheelMsg{Button: tea.MouseWheelDown, Y: 0}, tea.MouseClickMsg{Button: tea.MouseLeft, Y: 0, X: 20})
	if m.workspace != firstTab || m.inbox.panel.detail.Current() != r {
		t.Fatal("review allowed tab navigation")
	}
	view := checkFrame(t, m, 96, 40)
	for _, want := range []string{"propose_export", "private-reader", "PRODUCTION", "database-role", "123 rows", "4096 JSON bytes", "8192", "9999", "private-dir", "Mask", "email", "csv", "Grant expires", "Review by", r.Nonce, `\u6771\u4eac\x1b`} {
		if !strings.Contains(view, want) {
			t.Fatalf("missing %q from private review", want)
		}
	}
	if strings.Contains(view, "unsaved") || strings.ContainsAny(m.View().Content, "\x1b") {
		t.Fatal("leaked draft or raw control")
	}
	f.key("a")
	op.SQL = "SELECT 'second' AS email"
	two := f.send(t.Context(), op)
	second := f.event(t, false)
	if m.inbox.panel.detail.Current() != r || strings.Contains(m.View().Content, "second") || !strings.Contains(m.View().Content, "Enter approve once") {
		t.Fatal("concurrent arrival replaced or disarmed review")
	}
	f.key(tea.KeyEscape, tea.KeyEnter)
	if m.inbox.panel.detail == nil {
		t.Fatal("Esc did not disarm")
	}
	f.key("a")
	step(m, tea.WindowSizeMsg{Width: 32, Height: 11})
	f.key(tea.KeyEnter, "r")
	if m.inbox.panel.detail == nil || strings.Contains(m.View().Content, "private-") {
		t.Fatal("decision from a hidden view")
	}
	checkFrame(t, m, 32, 12)
	f.key(tea.KeyEnter)
	for range 8 {
		f.key(tea.KeyPgDown)
	}
	f.key("a", tea.KeyEnter)
	agentDecision(t, one, true)
	if f.event(t, true) != r || m.inbox.panel.detail != nil || m.inbox.panel.selected().request != second {
		t.Fatal("wrong request retired")
	}
	private(m.View().Content)
	f.key(tea.KeyEnter, "v", "r")
	agentDecision(t, two, false)
	if f.event(t, true) != second || len(m.inbox.pending) != 0 {
		t.Fatal("wrong rejection")
	}
	f.key(tea.KeyEscape)
	if m.workspace != firstTab || m.activePanel != panelQuery || m.queryeditor.SQL() != "SELECT 'unsaved'" || m.hasRunningSQL() {
		t.Fatal("review changed draft or focus")
	}
}

func TestAgentInboxWithdrawalAndRestart(t *testing.T) {
	f := newAgentFixture(t)
	m := f.Model
	m.queryeditor.SetQuery("SELECT 'draft'")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	op := approval.Operation{Tool: "query", SQL: "SELECT 'private-query'"}
	one := f.send(ctx, op)
	first := f.event(t, false)
	checkFrame(t, m, 100, 40)
	f.key("va")
	two := f.send(t.Context(), op)
	second := f.event(t, false)
	cancel()
	agentDecision(t, one, false)
	if f.event(t, true) != first {
		t.Fatal("wrong withdrawal")
	}
	f.key(tea.KeyEnter)
	if m.inbox.panel.detail != nil || m.inbox.panel.selected().request != second || strings.Contains(m.View().Content, "private-query") {
		t.Fatal("confirmation or private detail survived withdrawal")
	}
	f.key("v", "a", "q")
	if m.quitPrompt == nil || m.inbox.panel.detail != nil {
		t.Fatal("quit bypassed draft guard or kept approval armed")
	}
	f.key(tea.KeyEscape, "s", tea.KeyEscape)
	if m.inbox.listener == nil {
		t.Fatal("unconfirmed stop")
	}
	f.key("sy")
	agentDecision(t, two, false)
	if m.inbox.listener != nil || len(m.inbox.pending) != 0 {
		t.Fatal("listener or private state survived stop")
	}
	old := f.wait()
	f.key("l", tea.PasteMsg{Content: f.dir})
	f.wait = step(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if step(m, old) != nil || m.inbox.listener == nil {
		t.Fatal("late event stopped replacement listener")
	}
	expired := time.Now().Add(-time.Second)
	op.ExpiresAt = &expired
	stale := f.send(t.Context(), op)
	f.event(t, false)
	f.key("va", tea.KeyEnter)
	if len(m.inbox.pending) != 0 || m.inbox.panel.detail != nil || !strings.Contains(m.View().Content, "No pending reviews") {
		t.Fatal("accepted an expired grant")
	}
	agentDecision(t, stale, false)
	f.event(t, true)
	op.ExpiresAt = nil
	live := f.send(t.Context(), op)
	f.event(t, false)
	m.Close()
	agentDecision(t, live, false)
	if _, err := os.Stat(filepath.Join(f.dir, "review.sock")); !os.IsNotExist(err) {
		t.Fatal("socket left behind")
	}
}

func TestAgentInboxPublicStatusAndCancel(t *testing.T) {
	f := newAgentFixture(t)
	m := f.Model
	t.Setenv(activity.Environment, "1")
	parent, stop, err := activity.Start(t.Context(), "", true, false)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	call := activity.Begin(parent, ctx, cancel, "query", activity.Scope{Task: "private-label"})
	activity.PendingReview(call, true)
	p := m.inbox.panel
	for until := time.Now().Add(4 * time.Second); len(p.rows) == 0 && time.Now().Before(until); {
		time.Sleep(25 * time.Millisecond)
		step(m, p.read())
	}
	id := activity.CallID(call)
	if len(p.rows) != 1 || p.selected().call.ID != id || strings.Contains(m.View().Content, "private-label") {
		t.Fatal("missing or unsafe published notice")
	}
	f.key("va", tea.KeyEnter)
	if p.detail != nil {
		t.Fatal("published metadata made a decision possible")
	}
	f.key("c")
	step(m, agentStatus{panel: p, reviews: []activity.PendingCall{{ID: "replacement", Tool: "query"}}})
	if p.confirm != nil || step(m, tea.KeyPressMsg{Code: 'y'}) != nil {
		t.Fatal("transferred confirmation to replacement")
	}
	step(m, p.read())
	result := f.send(call, approval.Operation{Tool: "query", SQL: "SELECT 1", ActivityID: id})
	r := f.event(t, false)
	if len(p.rows) != 1 || p.selected().request != r || p.selected().call.ID != id {
		t.Fatal("published and local views did not converge")
	}
	f.key("c", tea.KeyEscape, "c")
	cmd := step(m, tea.KeyPressMsg{Code: 'y'})
	if cmd == nil {
		t.Fatal("no cancel command")
	}
	f.key("v")
	if p.detail != nil {
		t.Fatal("opened review while cancelling")
	}
	step(m, cmd())
	if len(m.inbox.pending) != 0 {
		t.Fatal("still offered the cancelled request")
	}
	agentDecision(t, result, false)
	f.event(t, true)
	if call.Err() != context.Canceled || len(p.rows) != 0 || !strings.Contains(m.View().Content, "Cancellation requested") {
		t.Fatal("lost confirmed cancellation")
	}
}
