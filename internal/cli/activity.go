package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/lealencar/lazydb/internal/activity"
	"github.com/lealencar/lazydb/internal/approval"
	"github.com/lealencar/lazydb/internal/mcpserver"
)

const activityHelp = "Set LAZYDB_ACTIVITY=1 on each MCP server to publish private request metadata. Use lazydb activity in a separate operator terminal to follow tasks, cancel calls or revoke grants. Add --approvals DIR to host a private review inbox."

var errActivityUsage = errors.New("lazydb activity [--approvals DIR] requires terminal input and output")

func (o options) startActivity(ctx context.Context, stderr io.Writer) (context.Context, func()) {
	parent, closeActivity, err := activity.Start(ctx, o.name, o.demo, o.discoveryPath != "")
	if err != nil {
		fmt.Fprintln(stderr, `{"warning":"lazydb could not open the private activity store"}`)
	}
	return parent, closeActivity
}

const (
	runningTab = iota
	grantsTab
	recentTab
	reviewTab
	tabCount
)

var activityTabs = [tabCount]string{"Running", "Grants", "Recent", "Review"}

type activityData struct {
	rows                            [tabCount][]activity.Record
	sessions                        int
	now                             time.Time
	disconnected, grantsUnavailable bool
}

func readActivity() tea.Msg {
	s, err := activity.Read()
	grants, grantErr := mcpserver.ListGrants()
	d := activityData{sessions: s.Sessions, now: time.Now(), disconnected: err != nil, grantsUnavailable: grantErr != nil}
	d.rows[runningTab], d.rows[reviewTab], d.rows[recentTab] = s.Running, s.Review, s.Recent
	// Resolve names only from local grant receipts. Never open a profile,
	// provider or target just to render a request.
	names := map[string]string{}
	slices.SortFunc(grants, func(a, b mcpserver.Grant) int {
		if a.Status == "active" && b.Status != "active" {
			return -1
		}
		if b.Status == "active" && a.Status != "active" {
			return 1
		}
		return b.CreatedAt.Compare(a.CreatedAt)
	})
	for _, g := range grants {
		names[g.ID] = g.Profile
		d.rows[grantsTab] = append(d.rows[grantsTab], activity.Record{
			ID: g.ID, Task: g.Task, Target: g.Profile, Tool: strings.Join(g.Tools, ", "),
			Started: g.CreatedAt, Expires: g.ExpiresAt, Status: g.Status,
		})
	}
	for _, tab := range []int{runningTab, reviewTab, recentTab} {
		for i, r := range d.rows[tab] {
			if name := names[r.GrantID]; name != "" && activity.Profile(name) == r.Target {
				d.rows[tab][i].Target = name
			}
		}
	}
	return d
}

type activityAction struct {
	revoke bool
	row    activity.Record
}

type activityResult string

func (a activityAction) run() tea.Msg {
	if a.revoke {
		// Refresh again after confirmation. Another operator may already
		// have removed or revoked this exact grant.
		grants, err := mcpserver.ListGrants()
		if err == nil {
			for _, g := range grants {
				if g.ID == a.row.ID && g.Status == "active" && g.Task == a.row.Task && g.Profile == a.row.Target && g.ExpiresAt.Equal(a.row.Expires) {
					if _, err := mcpserver.RevokeGrant(g.ID); err == nil {
						return activityResult("Grant revoked")
					}
				}
			}
		}
		return activityResult("Grant unavailable or changed")
	}
	if activity.RequestCancel(a.row.ID) != nil {
		return activityResult("Request unavailable or changed")
	}
	return activityResult("Cancel requested · check Recent")
}

type activityView struct {
	activityData
	source activityData
	activityInbox
	task               *activityTask
	width, height, tab int
	cursor             [tabCount]int
	colors, busy       bool
	confirm            *activityAction
	notice             string
}

func newActivityView(colors bool) *activityView { return &activityView{colors: colors} }
func (m *activityView) Init() tea.Cmd {
	if m.inbox != nil {
		return tea.Batch(readActivity, m.nextEvent())
	}
	return readActivity
}

func (m *activityView) selection() ([]activity.Record, *int) {
	if m.task != nil {
		return m.task.rows, &m.task.cursor
	}
	return m.rows[m.tab], &m.cursor[m.tab]
}

func (m *activityView) selected() activity.Record {
	rows, cursor := m.selection()
	if len(rows) == 0 {
		return activity.Record{}
	}
	return rows[*cursor]
}

func activityIndex(rows []activity.Record, id string, fallback int) int {
	if found := slices.IndexFunc(rows, func(r activity.Record) bool { return r.ID == id }); found >= 0 {
		return found
	}
	return max(0, min(fallback, len(rows)-1))
}

func (m *activityView) refresh(data activityData) {
	// Keep the public snapshot separate from transient, inbox-only rows.
	m.source = data
	data.rows[reviewTab] = m.withPending(data)
	for tab, rows := range data.rows {
		idx := m.cursor[tab]
		if tab == recentTab && idx == 0 && m.task == nil {
			continue // Follow the newest outcome until the operator scrolls.
		}
		if old := m.rows[tab]; idx < len(old) {
			m.cursor[tab] = activityIndex(rows, old[idx].ID, idx)
		}
	}
	m.activityData = data
	if m.task != nil {
		m.task.refresh(data, m.selected().ID)
	}
	// Never transfer a confirmation to a replacement row at the old cursor.
	if a := m.confirm; a != nil {
		if r := m.selected(); r.ID != a.row.ID || r.Status != a.row.Status || r.Target != a.row.Target || r.Task != a.row.Task {
			m.confirm = nil
			m.notice = "Selection changed · no action"
		}
	}
}

func (m *activityView) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.confirm = nil
		if m.detail != nil {
			m.detail.Update(msg)
		}
	case activityData:
		m.refresh(msg)
		return m, tea.Tick(time.Second, func(time.Time) tea.Msg { return readActivity() })
	case approval.Event:
		if m.inbox != nil {
			m.event(msg)
			return m, m.nextEvent()
		}
	case activityResult:
		m.busy = false
		m.notice = string(msg)
	case tea.KeyPressMsg:
		if m.detail != nil {
			return m, m.reviewKey(msg)
		}
		return m, m.key(msg.String())
	}
	return m, nil
}

func (m *activityView) key(k string) tea.Cmd {
	if k == "ctrl+c" || k == "q" {
		return tea.Quit
	}
	if a := m.confirm; a != nil {
		switch k {
		case "esc", "n", "enter":
			m.confirm = nil
		case "y":
			m.confirm = nil
			m.busy = true
			m.notice = "Sending request…"
			return a.run
		}
		return nil
	}
	if k == "esc" {
		if m.task != nil {
			m.task, m.notice = nil, ""
			return nil
		}
		return tea.Quit
	}
	if m.small() {
		return nil
	}
	rows, cursor := m.selection()
	idx := *cursor
	switch k {
	case "enter":
		if m.task == nil {
			m.openTask()
		}
		return nil
	case "v":
		m.openReview()
		return nil
	case "tab", "right", "l":
		m.task = nil
		m.tab = (m.tab + 1) % tabCount
	case "shift+tab", "left", "h":
		m.task = nil
		m.tab = (m.tab + tabCount - 1) % tabCount
	case "1", "2", "3", "4":
		m.task = nil
		m.tab = int(k[0] - '1')
	case "up", "k":
		idx--
	case "down", "j":
		idx++
	case "pgdown":
		idx += m.pageSize()
	case "pgup":
		idx -= m.pageSize()
	case "home", "g":
		idx = 0
	case "end", "G":
		idx = len(rows) - 1
	case "c", "r":
		if m.busy {
			return nil
		}
		row := m.selected()
		revoke := k == "r"
		if revoke && m.isGrant(row) && row.Status == "active" || !revoke && m.canCancel(row) {
			m.notice = ""
			m.confirm = &activityAction{revoke, row}
		} else if revoke {
			m.notice = "Select an active grant"
		} else {
			m.notice = "Select a live request"
		}
		return nil
	default:
		return nil
	}
	if !m.busy {
		m.notice = ""
	}
	*cursor = max(0, min(idx, len(rows)-1))
	return nil
}
