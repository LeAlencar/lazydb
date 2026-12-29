//go:build linux || darwin

package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/lealencar/lazydb/internal/activity"
	"github.com/lealencar/lazydb/internal/approval"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/export"
	"github.com/lealencar/lazydb/internal/mcpserver"
)

func activityRefreshUntil(t *testing.T, m *activityView, ready func() bool) {
	t.Helper()
	for until := time.Now().Add(4 * time.Second); time.Now().Before(until); time.Sleep(25 * time.Millisecond) {
		m.Update(readActivity())
		if ready() {
			return
		}
	}
	t.Fatal("missing activity update", m.View().Content)
}

// Two servers share the operator inbox and use the same public task label.
// Drive the real review socket, MCP middleware and publisher together.
func TestActivityReviewAndExport(t *testing.T) {
	reportMaskProfiles(t)
	t.Setenv(activity.Environment, "1")
	saveReportSQL(t, "orders", "SELECT id, 'private_mail' AS email, {{p:text}} AS private_label FROM orders ORDER BY id")
	dst := grantOutputDir(t)
	out, _ := run(t, "", 0, append(reportGrantArgs(dst), "--limit", "2", "--output-format", "html", "--json")...)
	var created struct{ Grant mcpserver.Grant }
	if json.Unmarshal([]byte(out), &created) != nil || created.Grant.ID == "" {
		t.Fatal("missing report grant")
	}
	query, err := mcpserver.CreateGrant(mcpserver.GrantScope{
		Profile: "reader", Task: created.Grant.Task, Tools: []string{"query"}, TimeoutMS: 15000, MaxRows: 1, MaxBytes: 4096,
	}, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	dir, inbox := approvalInbox(t)
	m := newActivityView(false)
	m.inbox = inbox
	// Keep the full destination visible even under a long or non-ASCII TMPDIR.
	quotedDir := strconv.QuoteToASCII(dst)
	wide := tea.WindowSizeMsg{Width: max(120, len("| New files  ")+len(quotedDir)), Height: 40}
	m.Update(wide)
	key := func(code rune) { m.Update(tea.KeyPressMsg{Code: code}) }
	event := func(removed bool) *approval.Request {
		t.Helper()
		r := approvalEvent(t, inbox, removed)
		m.Update(approval.Event{Request: r, Removed: removed})
		return r
	}
	reports, _ := approvalSession(t, dir, "--grant", created.Grant.ID)
	queries, _ := approvalSession(t, dir, "--grant", query.ID)
	reportDone := beginReview(t.Context(), reports, "run_report", map[string]any{"name": "orders", "params": []string{"p=private_input"}})
	reportReq := event(false)
	queryDone := beginReview(t.Context(), queries, "query", map[string]any{"sql": "SELECT 'private_query'"})
	queryReq := event(false)
	key('4')
	if reportReq.ActivityID == "" || queryReq.ActivityID == reportReq.ActivityID || len(m.pending) != 2 {
		t.Fatal("missing distinct review IDs")
	}
	activityRefreshUntil(t, m, func() bool { return len(m.source.rows[reviewTab]) == 2 })
	if len(m.rows[reviewTab]) != 2 || m.selected().ID != reportReq.ActivityID || m.selected().GrantID != created.Grant.ID {
		t.Fatal("public and private rows did not converge", m.View().Content)
	}
	key(tea.KeyEnter)
	if len(m.task.rows) != 2 || !strings.Contains(m.View().Content, "v review") || strings.Contains(m.View().Content, "private_") {
		t.Fatal(m.View().Content)
	}
	key('v')
	if view := m.View().Content; !strings.Contains(view, "private_input") || !strings.Contains(view, quotedDir) || strings.Contains(view, "private_query") {
		t.Fatal("wrong private request")
	}
	key('a')
	key(tea.KeyEsc)
	key(tea.KeyEnter)
	if m.detail == nil {
		t.Fatal("Esc did not disarm")
	}
	key(tea.KeyEsc)
	if m.detail != nil || m.selected().ID != reportReq.ActivityID || strings.Contains(m.View().Content, "private_") {
		t.Fatal("did not restore task focus")
	}
	key('v')
	key('a')
	m.Update(tea.WindowSizeMsg{Width: 31, Height: 8})
	key(tea.KeyEnter)
	key('r')
	if m.detail == nil || strings.Contains(m.View().Content, "private_") {
		t.Fatal("decision from hidden review")
	}
	m.Update(wide)
	key('a')
	key(tea.KeyEnter)
	if m.detail != nil || len(m.pending) != 1 || event(true) != reportReq {
		t.Fatal("unexpected decision or retained request")
	}
	var receipt export.Summary
	if json.Unmarshal([]byte(finishReview(t, reportDone, true)), &receipt) != nil || len(receipt.Files) != 2 {
		t.Fatal("missing export")
	}
	activityRefreshUntil(t, m, func() bool { return m.selected().Status == "ok" })
	if m.selected().ID != reportReq.ActivityID || m.selected().Receipt != (activity.Receipt{Rows: 2, Files: 2, Masked: 2, Truncated: true}) {
		t.Fatal("lost export focus or summary", m.View().Content)
	}
	view := m.View().Content
	for _, want := range []string{"2 files", "2 rows each", "truncated", "2 masked columns"} {
		if !strings.Contains(view, want) {
			t.Fatal("missing receipt detail", view)
		}
	}
	key(tea.KeyEsc)
	if m.tab != reviewTab || m.selected().ID != queryReq.ActivityID {
		t.Fatal("lost remaining review")
	}
	key('v')
	key('r')
	if event(true) != queryReq {
		t.Fatal("rejected wrong request")
	}
	finishReview(t, queryDone, false)
	activityRefreshUntil(t, m, func() bool { return len(m.rows[recentTab]) == 2 })
	if r := m.rows[recentTab][0]; r.Status != "denied" || r.Receipt.Files != 0 || m.detail != nil || len(m.pending) != 0 {
		t.Fatal("wrong rejection or retained details")
	}
	path, _ := config.Path()
	db, err := os.ReadFile(filepath.Join(filepath.Dir(path), "activity", "requests.db"))
	if err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{"SELECT", "private_", "orders", dst, dir, "reader", "MASK_TEST_URL", reportReq.Nonce, queryReq.Nonce, reportReq.Session, receipt.Files[0], receipt.Files[1]} {
		if bytes.Contains(db, []byte(private)) || strings.Contains(view, private) && private != "reader" {
			t.Fatal("sensitive data reached shared activity or task summary")
		}
	}
}

func TestActivityReviewWithdrawal(t *testing.T) {
	for _, mode := range []string{"cancel", "revoke", "expire", "disconnect"} {
		t.Run(mode, func(t *testing.T) {
			reportMaskProfiles(t)
			t.Setenv(activity.Environment, "1")
			ttl := time.Minute
			if mode == "expire" {
				ttl = 2 * time.Second
			}
			g, err := mcpserver.CreateGrant(mcpserver.GrantScope{Profile: "reader", Task: "ticket", Tools: []string{"query"}, TimeoutMS: 10000, MaxRows: 1, MaxBytes: 4096}, ttl)
			if err != nil {
				t.Fatal(err)
			}
			dir, inbox := approvalInbox(t)
			s, _ := approvalSession(t, dir, "--grant", g.ID)
			done := beginReview(t.Context(), s, "query", map[string]any{"sql": "SELECT 'private_query'"})
			m := newActivityView(false)
			m.inbox = inbox
			m.Update(tea.WindowSizeMsg{Width: 90, Height: 30})
			r := approvalEvent(t, inbox, false)
			m.Update(approval.Event{Request: r})
			activityRefreshUntil(t, m, func() bool { return len(m.source.rows[reviewTab]) == 1 })
			m.key("4")
			m.key("enter")
			switch mode {
			case "cancel", "revoke":
				if mode == "cancel" {
					m.key("c")
				} else {
					m.key("home")
					m.key("r")
				}
				cmd := m.key("y")
				if cmd == nil {
					t.Fatal("missing confirmed task action")
				}
				m.Update(cmd())
			case "expire", "disconnect":
				m.key("v")
				m.Update(tea.KeyPressMsg{Code: 'a'})
				if m.detail == nil {
					t.Fatal("missing private review")
				}
				if mode == "disconnect" {
					inbox.Close()
				}
			}
			if mode == "disconnect" {
				m.Update(m.nextEvent()())
				if m.inbox != nil || !strings.Contains(m.View().Content, "disconnected") {
					t.Fatal("lost disconnect status")
				}
			} else {
				m.Update(approval.Event{Request: approvalEvent(t, inbox, true), Removed: true})
			}
			m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
			if m.detail != nil || len(m.pending) != 0 || strings.Contains(m.View().Content, "private_query") {
				t.Fatal("stale private review")
			}
			finishReview(t, done, false)
			activityRefreshUntil(t, m, func() bool { return len(m.rows[recentTab]) == 1 })
			status := "denied"
			if mode == "cancel" {
				status = "cancelled"
			}
			if m.rows[recentTab][0].Status != status {
				t.Fatal("wrong outcome", m.rows[recentTab][0].Status)
			}
			if mode == "revoke" && m.rows[grantsTab][0].Status != "revoked" || mode == "expire" && m.rows[grantsTab][0].Status != "expired" {
				t.Fatal("wrong grant state")
			}
		})
	}
}
