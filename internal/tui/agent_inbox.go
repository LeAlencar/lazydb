package tui

import (
	"context"
	"runtime"
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/lealencar/lazydb/internal/activity"
	"github.com/lealencar/lazydb/internal/approval"
)

// The terminal owns one optional endpoint across all workspaces. Only the
// panel reads published activity. Closing it drops the snapshot and any
// confirmation, while the socket keeps receiving arrivals and withdrawals.
type agentInbox struct {
	listener   *approval.Inbox
	pending    []*approval.Request
	panel      *agentPanel
	cancelling *agentRow
}

type agentPanel struct {
	ctx                  context.Context
	cancel               context.CancelFunc
	more                 bool
	published            []activity.PendingCall
	rows                 []agentRow
	cursor               int
	detail               *approval.View
	directory            *string
	confirm              *agentRow
	stopping             bool
	loading, unavailable bool
	notice               string
}

type agentRow struct {
	request *approval.Request
	call    activity.PendingCall
}

func (p *agentPanel) selected() agentRow {
	if len(p.rows) == 0 {
		return agentRow{}
	}
	return p.rows[p.cursor]
}

type agentEvent struct {
	listener *approval.Inbox
	approval.Event
}

func (i *agentInbox) nextEvent() tea.Cmd {
	listener := i.listener
	return func() tea.Msg {
		return agentEvent{listener, <-listener.Events}
	}
}

type agentStatus struct {
	panel             *agentPanel
	reviews           []activity.PendingCall
	more, unavailable bool
}

type agentPoll struct{ panel *agentPanel }
type agentCancelResult struct {
	panel *agentPanel
	sent  bool
}

func (p *agentPanel) read() tea.Msg {
	calls, more, err := activity.ReadPending(p.ctx)
	return agentStatus{p, calls, more, err != nil}
}

func (i *agentInbox) open() tea.Cmd {
	ctx, cancel := context.WithCancel(context.Background())
	i.panel = &agentPanel{ctx: ctx, cancel: cancel, loading: true}
	i.refresh()
	return i.panel.read
}

func (i *agentInbox) hide() {
	if i.panel != nil {
		i.panel.cancel()
		i.panel = nil
	}
}

func (i *agentInbox) stop() {
	if i.listener != nil {
		i.listener.Close()
		i.listener, i.pending = nil, nil
		if p := i.panel; p != nil {
			p.detail, p.confirm, p.stopping = nil, nil, false
			i.refresh()
		}
	}
}

// Socket events belong to a particular listener, never to whichever tab
// was active when the wait started. Ignore late replies after stop/reopen.
func (i *agentInbox) update(msg tea.Msg) (tea.Cmd, bool) {
	p := i.panel
	switch v := msg.(type) {
	case agentEvent:
		if i.listener == nil || v.listener != i.listener {
			return nil, true
		}
		switch {
		case v.Request == nil:
			i.stop()
			if p != nil {
				p.notice = "Listener disconnected"
			}
			return nil, true
		case v.Removed:
			i.remove(v.Request)
		default:
			i.pending = append(i.pending, v.Request)
			i.refresh()
		}
		return i.nextEvent(), true
	case agentPoll:
		if p != nil && p == v.panel {
			return p.read, true
		}
	case agentStatus:
		if p != nil && p == v.panel {
			p.published, p.more, p.loading, p.unavailable = v.reviews, v.more, false, v.unavailable
			i.refresh()
			return tea.Tick(time.Second, func(time.Time) tea.Msg { return agentPoll{p} }), true
		}
	case agentCancelResult:
		row := i.cancelling
		i.cancelling = nil
		if v.sent && row != nil && slices.Contains(i.pending, row.request) {
			// Don't offer approval while the publisher is acknowledging
			// cancellation. Its socket may remain live until the next poll.
			i.remove(row.request)
		}
		if p != nil && p == v.panel {
			p.notice = "Request no longer available"
			if v.sent {
				p.notice = "Cancellation requested"
			}
		}
	case tea.WindowSizeMsg:
		if p != nil {
			p.confirm, p.stopping = nil, false
			if p.detail != nil {
				p.detail.Update(v)
			}
		}
		return nil, false // Also resize the editor behind the panel.
	default:
		return nil, false
	}
	return nil, true
}

func (i *agentInbox) remove(r *approval.Request) {
	i.pending = slices.DeleteFunc(i.pending, func(other *approval.Request) bool { return other == r })
	if p := i.panel; p != nil && r.ActivityID != "" {
		p.published = slices.DeleteFunc(p.published, func(c activity.PendingCall) bool {
			return c.ID == r.ActivityID && c.Tool == r.Tool
		})
	}
	i.refresh()
}

func agentExpired(r *approval.Request, now time.Time) bool {
	return !r.Deadline.After(now) || r.ExpiresAt != nil && !r.ExpiresAt.After(now)
}

// Activity IDs correlate optional status rows only. Even two identical
// proposals with the same public labels retain distinct socket identities.
func (i *agentInbox) refresh() {
	now := time.Now()
	i.pending = slices.DeleteFunc(i.pending, func(r *approval.Request) bool {
		if agentExpired(r, now) {
			r.Decide(false)
			return true
		}
		return false
	})
	p := i.panel
	if p == nil {
		return
	}
	old := p.selected()
	p.rows = nil
	for _, r := range i.pending {
		p.rows = append(p.rows, agentRow{request: r})
	}
	for _, c := range p.published {
		if c.ID == "" || !c.Expires.IsZero() && !c.Expires.After(now) {
			continue
		}
		match := slices.IndexFunc(i.pending, func(r *approval.Request) bool {
			return r.ActivityID == c.ID && r.Tool == c.Tool
		})
		if match >= 0 {
			p.rows[match].call = c
		} else {
			p.rows = append(p.rows, agentRow{call: c})
		}
	}
	p.cursor = min(p.cursor, max(0, len(p.rows)-1))
	for n, row := range p.rows {
		if old.request != nil && old.request == row.request || old.request == nil && old.call.ID != "" && old.call == row.call {
			p.cursor = n
			break
		}
	}
	if p.confirm != nil && *p.confirm != p.selected() {
		p.confirm, p.notice = nil, "Request changed"
	}
	if p.detail != nil && p.detail.Current() != p.selected().request {
		p.detail, p.notice = nil, "Request withdrawn or expired"
	}
}

func (m *Model) agentInboxInput(msg tea.Msg) tea.Cmd {
	i := &m.inbox
	p := i.panel
	if paste, ok := msg.(tea.PasteMsg); ok && p.directory != nil && m.width >= 32 && m.height >= 12 {
		p.appendPath(paste.Content)
		return nil
	}
	key, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return nil
	}
	k := key.String()
	if k == "ctrl+c" || k == "q" && p.directory == nil {
		p.detail, p.confirm, p.stopping, p.directory = nil, nil, false, nil
		return m.requestQuit()
	}
	if m.width < 32 || m.height < 12 {
		if k == "esc" {
			i.hide()
		}
		return nil
	}
	if p.directory != nil {
		return i.directoryKey(key, m.width, m.height)
	}
	if p.detail != nil {
		r := p.detail.Current()
		if agentExpired(r, time.Now()) {
			i.refresh()
			return nil
		}
		p.detail.Update(key)
		if p.detail.Current() == nil {
			p.detail = nil
			if k != "esc" {
				i.remove(r)
				p.notice = "Decision sent"
			}
		}
		return nil
	}
	if p.stopping {
		p.stopping = false
		if k == "y" {
			i.stop()
			p.notice = "Listener stopped"
		}
		return nil
	}
	row := p.selected()
	if p.confirm != nil {
		confirmed := *p.confirm
		p.confirm = nil
		i.refresh()
		if k == "y" && confirmed == p.selected() {
			i.cancelling = &confirmed
			p.notice = "Sending cancellation"
			id := confirmed.call.ID
			return func() tea.Msg { return agentCancelResult{p, activity.RequestCancel(id) == nil} }
		}
		return nil
	}
	p.notice = ""
	switch k {
	case "esc", "ctrl+k":
		i.hide()
	case "l":
		if i.listener == nil {
			p.directory = new(string)
		}
	case "s":
		p.stopping = i.listener != nil
	case "up", "k":
		p.cursor = max(0, p.cursor-1)
	case "down", "j":
		p.cursor = max(0, min(len(p.rows)-1, p.cursor+1))
	case "v":
		if row.request == nil {
			p.notice = "No local request here"
		} else if i.cancelling != nil && i.cancelling.request == row.request {
			p.notice = "Sending cancellation"
		} else if agentExpired(row.request, time.Now()) {
			i.refresh()
			p.notice = "Request expired"
		} else {
			p.detail = approval.Detail(row.request, true)
			p.detail.Update(tea.WindowSizeMsg{Width: m.width, Height: m.height})
		}
	case "c":
		if i.cancelling != nil {
			p.notice = "Sending cancellation"
		} else if row.call.ID != "" {
			p.confirm = &row
		} else {
			p.notice = "No published call here"
		}
	}
	return nil
}

func (p *agentPanel) appendPath(s string) {
	if len(*p.directory)+len(s) > 256 {
		*p.directory = ""
		p.notice = "Path too long"
		return
	}
	p.notice = ""
	*p.directory += s
}

func (i *agentInbox) directoryKey(key tea.KeyPressMsg, width, height int) tea.Cmd {
	p := i.panel
	switch key.String() {
	case "esc":
		p.directory, p.notice = nil, ""
	case "ctrl+u":
		*p.directory, p.notice = "", ""
	case "backspace":
		r := []rune(*p.directory)
		*p.directory = string(r[:max(0, len(r)-1)])
	case "enter":
		if i.listener != nil || !p.pathVisible(width, height) {
			return nil
		}
		listener, err := approval.Listen(context.Background(), *p.directory)
		if err != nil {
			p.notice = "Check private dir or socket"
			if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
				p.notice = "Linux or macOS required"
			}
			return nil
		}
		i.listener, p.directory, p.notice = listener, nil, ""
		return i.nextEvent()
	default:
		p.appendPath(key.Text)
	}
	return nil
}
