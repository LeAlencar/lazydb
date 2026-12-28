package cli

import "github.com/lealencar/lazydb/internal/activity"

// Labels and short IDs are display text. A grant can span sessions, while
// ungranted calls belong only to the session that published them.
type activityTask struct {
	name, grant, session string
	rows                 []activity.Record
	cursor               int
}

func (m *activityView) openTask() {
	r := m.selected()
	if r.ID == "" {
		return
	}
	t := &activityTask{name: r.Task, grant: r.GrantID, session: r.Session}
	if m.tab == grantsTab {
		t.grant = r.ID
	}
	if t.grant == "" && t.session == "" {
		m.notice = "Inbox only · v review"
		return
	}
	t.refresh(m.activityData, r.ID)
	m.task, m.notice = t, ""
}

func (t *activityTask) refresh(data activityData, focus string) {
	t.rows = t.rows[:0]
	for _, tab := range []int{grantsTab, reviewTab, runningTab, recentTab} {
		for _, r := range data.rows[tab] {
			if tab == grantsTab {
				if r.ID == t.grant {
					t.rows = append(t.rows, r)
				}
			} else if t.grant == r.GrantID && (t.grant != "" || r.Session == t.session) {
				t.rows = append(t.rows, r)
			}
		}
	}
	t.cursor = activityIndex(t.rows, focus, t.cursor)
}

func (m *activityView) isGrant(r activity.Record) bool {
	if m.task != nil {
		return r.ID != "" && r.ID == m.task.grant
	}
	return m.tab == grantsTab
}

func (m *activityView) canCancel(r activity.Record) bool {
	return !m.isGrant(r) && (r.Status == activity.Running || r.Status == activity.Review && r.Session != "")
}
