package cli

import (
	"context"
	"crypto/rand"
	"io"
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/lealencar/lazydb/internal/activity"
	"github.com/lealencar/lazydb/internal/approval"
)

func (p printer) activity(ctx context.Context, in io.Reader, dir string) int {
	m := newActivityView(p.colors)
	if dir != "" {
		inbox, err := approval.Listen(ctx, dir)
		if err != nil {
			return report(p.err, false, 1, err)
		}
		defer inbox.Close()
		m.inbox = inbox
	}
	return p.browseTerminal(ctx, in, "activity", m)
}

// Only this in-memory inbox holds private requests. The public snapshot
// alone can never create a decision or populate the review screen.
type activityInbox struct {
	inbox   *approval.Inbox
	pending []pendingReview
	detail  *approval.View
}

type pendingReview struct {
	request *approval.Request
	row     activity.Record
}

func (i *activityInbox) nextEvent() tea.Cmd {
	if i.inbox == nil {
		return nil
	}
	events := i.inbox.Events
	return func() tea.Msg { return <-events } // Zero event on disconnect.
}

func (m *activityView) event(e approval.Event) {
	switch {
	case e.Request == nil:
		m.activityInbox = activityInbox{}
		m.notice = "Review inbox disconnected"
	case e.Removed:
		m.pending = slices.DeleteFunc(m.pending, func(p pendingReview) bool { return p.request == e.Request })
		if m.detail != nil && m.detail.Current() == e.Request {
			m.detail = nil
			m.notice = "Review withdrawn"
		}
	default:
		id := e.Request.ActivityID
		if id == "" {
			id = rand.Text()
		}
		m.pending = append(m.pending, pendingReview{e.Request, activity.Record{
			ID: id, Task: "Inbox", Target: "private", Tool: e.Request.Tool, Status: activity.Review,
			Started: time.Now(), Expires: e.Request.Deadline,
		}})
	}
	m.refresh(m.source)
}

// A socket request can precede its first heartbeat or have no publisher.
// Keep those reviews accessible without inventing a grant or live session.
func (i *activityInbox) withPending(d activityData) []activity.Record {
	rows := d.rows[reviewTab]
	if len(i.pending) == 0 {
		return rows
	}
	rows = slices.Clone(rows)
	for _, p := range i.pending {
		match := func(r activity.Record) bool { return r.ID == p.row.ID }
		if !slices.ContainsFunc(rows, match) && !slices.ContainsFunc(d.rows[runningTab], match) && !slices.ContainsFunc(d.rows[recentTab], match) {
			rows = append(rows, p.row)
		}
	}
	return rows
}

func (i *activityInbox) reviewFor(row activity.Record) *approval.Request {
	if row.Status == activity.Review {
		for _, p := range i.pending {
			if p.row.ID == row.ID && p.row.Tool == row.Tool {
				return p.request
			}
		}
	}
	return nil
}

func (m *activityView) openReview() {
	r := m.reviewFor(m.selected())
	if r == nil {
		m.notice = "No local review here"
		return
	}
	m.notice = ""
	m.detail = approval.Detail(r, m.colors)
	m.detail.Update(tea.WindowSizeMsg{Width: m.width, Height: m.height})
}

func (m *activityView) reviewKey(key tea.KeyPressMsg) tea.Cmd {
	r := m.detail.Current()
	_, cmd := m.detail.Update(key)
	if m.detail.Current() == nil {
		m.detail = nil
		if key.String() != "esc" {
			// Drop private data immediately, before the socket withdrawal.
			m.event(approval.Event{Request: r, Removed: true})
			m.notice = "Decision sent"
		}
	}
	return cmd
}
