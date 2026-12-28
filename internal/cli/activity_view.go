package cli

import (
	"fmt"
	"image/color"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/lealencar/lazydb/internal/activity"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/theme"
	"github.com/lealencar/lazydb/internal/tui/components"
)

func (m *activityView) small() bool { return m.width < 28 || m.height < 8 }
func (m *activityView) pageSize() int {
	if m.height >= 12 {
		return m.height - 8
	}
	return max(1, m.height-7)
}

func (m *activityView) paint(s string, fg color.Color, bold bool) string {
	if !m.colors {
		return s
	}
	return lipgloss.NewStyle().Foreground(fg).Bold(bold).Render(s)
}

func (m *activityView) heading() string {
	state := "Disconnected"
	switch {
	case m.now.IsZero():
		state = "Connecting…"
	case m.disconnected:
		state = "Store unavailable"
	case m.sessions == 1:
		state = "1 session"
	case m.sessions > 1:
		state = fmt.Sprintf("%d sessions", m.sessions)
	}
	if m.grantsUnavailable && m.width >= 60 {
		state += " · grants unavailable"
	}
	title := "lazydb  /  MCP activity"
	if m.width < 50 {
		title = "Activity"
	}
	if m.inbox != nil {
		inbox := fmt.Sprintf("4 Review · %d local", len(m.pending))
		if state == "Disconnected" {
			state = "No publishers"
		}
		if m.width < 70 {
			title = "Activity"
		}
		state = components.Across(m.width-ansi.StringWidth(title)-2, inbox, state)
	}
	return components.Across(m.width, m.paint(title, theme.Active.Primary, true), state)
}

func (m *activityView) tabs() string {
	if t := m.task; t != nil {
		scope := "Session " + shortActivityID(t.session)
		if t.grant != "" {
			scope = "Grant " + shortActivityID(t.grant)
		}
		name := ansi.Truncate("Task  "+render.Cell(t.name), m.width-ansi.StringWidth(scope)-2, "…")
		return components.Across(m.width, m.paint(name, theme.Active.Primary, true), scope)
	}
	var labels []string
	for i, name := range activityTabs {
		label := fmt.Sprintf("%d %s %d", i+1, name, len(m.rows[i]))
		if m.tab == i {
			label = m.paint("["+label+"]", theme.Active.Primary, true)
		}
		labels = append(labels, label)
	}
	if all := strings.Join(labels, "   "); ansi.StringWidth(all) <= m.width {
		return all
	}
	return components.Across(m.width, labels[m.tab], "Tab →")
}

func activityDuration(d time.Duration) string {
	if d < time.Second {
		return fmt.Sprintf("%dms", max(0, d.Milliseconds()))
	}
	if d >= time.Hour {
		return fmt.Sprintf("%dh%02dm", int(d.Hours()), int(d.Minutes())%60)
	}
	return d.Truncate(time.Second).String()
}

func (m *activityView) times(r activity.Record) (string, string) {
	end := r.Ended
	if end.IsZero() {
		end = m.now
	}
	expiry := "—"
	if !r.Expires.IsZero() {
		expiry = r.Expires.Local().Format("15:04:05")
		if !r.Expires.After(m.now) {
			expiry = "expired"
		}
	}
	return activityDuration(end.Sub(r.Started)), expiry
}

func activityCell(s string, w int) string {
	label := ansi.Truncate(render.Cell(s), w, "…")
	return label + strings.Repeat(" ", max(0, w-ansi.StringWidth(label)))
}

func (m *activityView) line(r activity.Record, header, selected bool) string {
	elapsed, expires := m.times(r)
	if header {
		r.Task, r.Target, r.Tool, r.Status = "TASK", "TARGET", "TOOL", "STATUS"
		elapsed, expires = "ELAPSED", "EXPIRES"
		if m.tab == grantsTab && m.task == nil {
			r.Tool, elapsed = "TOOLS", "AGE"
		}
	}
	w := m.width - 2
	var cells []string
	if m.task != nil {
		item, started, id := r.Tool, r.Started.Local().Format("15:04:05"), shortActivityID(r.ID)
		if header {
			item, started, id = "ITEM", "START", "ID"
		} else if m.isGrant(r) {
			item = "Grant"
		}
		switch {
		case w >= 66:
			cells = []string{activityCell(started, 8), activityCell(item, w-49), activityCell(id, 8), activityCell(elapsed, 9)}
		case w >= 40:
			cells = []string{activityCell(item, w-28), activityCell(id, 8)}
		default:
			cells = []string{activityCell(item, w-18)}
		}
	} else if w >= 78 {
		task := (w - 59) / 2
		cells = []string{activityCell(r.Task, task), activityCell(r.Target, w-59-task), activityCell(r.Tool, 16), activityCell(elapsed, 9), activityCell(expires, 8)}
	} else if w >= 48 {
		cells = []string{activityCell(r.Task, w-41), activityCell(r.Tool, 12), activityCell(elapsed, 7)}
	} else {
		cells = []string{activityCell(r.Task, w-18)}
	}
	status := render.Cell(r.Status)
	if m.reviewFor(r) != nil {
		status = "review here"
	}
	if !header && !selected {
		switch r.Status {
		case "cancelled", "timeout", "error", "denied", "revoked", "expired":
			status = m.paint(status, theme.Active.Error, false)
		case activity.Requested, activity.Review:
			status = m.paint(status, theme.Active.Warning, false)
		case "ok", "active":
			status = m.paint(status, theme.Active.Success, false)
		}
	}
	cells = append(cells, status)
	line := strings.Join(cells, "  ")
	if header {
		return m.paint("  "+line, theme.Active.Muted, true)
	}
	if selected {
		return m.paint("> "+line, theme.Active.Primary, true)
	}
	return "  " + line
}

func (m *activityView) empty() (string, string) {
	if m.task != nil {
		if m.disconnected {
			return "Activity store unavailable", "Check private permissions"
		}
		return "No retained calls", "Esc back to activity"
	}
	if m.now.IsZero() {
		return "Reading local activity…", ""
	}
	if m.tab == grantsTab {
		if m.grantsUnavailable {
			return "Grants unavailable", "Check grant permissions"
		}
		return "No local grants", "Create one with lazydb grants create"
	}
	if m.disconnected {
		return "Activity store unavailable", "Check private permissions"
	}
	if m.tab == recentTab {
		return "No recent outcomes", "Last 50 calls · 30 minutes"
	}
	if m.tab == reviewTab {
		if m.inbox != nil {
			return "No pending reviews", "Private inbox listening"
		}
		return "No pending reviews", "Requires a local review gate"
	}
	if m.sessions == 0 {
		return "No MCP sessions connected", "Set LAZYDB_ACTIVITY=1 on MCP"
	}
	return "No running requests", "Waiting for a tool call"
}

func shortActivityID(id string) string { return ansi.Truncate(render.Cell(id), 8, "") }

func (m *activityView) hints(r activity.Record) string {
	var keys []string
	if m.task != nil {
		keys = append(keys, "Esc back")
	} else if r.Session != "" || m.isGrant(r) && r.ID != "" {
		keys = append(keys, "Enter task")
	}
	if m.reviewFor(r) != nil {
		keys = append(keys, "v review")
	}
	if m.canCancel(r) {
		keys = append(keys, "c cancel")
	} else if m.isGrant(r) && r.Status == "active" {
		keys = append(keys, "r revoke")
	}
	nav := "↑↓ move"
	if m.task == nil {
		nav = "Tab switch · " + nav
	}
	hint := strings.Join(keys, " · ")
	if hint == "" {
		hint = nav
	} else if ansi.StringWidth(nav+" · "+hint) <= m.width {
		hint = nav + " · " + hint
	} else if ansi.StringWidth(hint) > m.width {
		hint = strings.Join(keys, " ")
	}
	return components.Across(m.width, hint, "q quit")
}

func (m *activityView) footer() []string {
	var first, second string
	r := m.selected()
	hint := m.hints(r)
	if r.ID != "" {
		elapsed, expires := m.times(r)
		first = render.Cell(r.Target + " · " + r.Tool + " · " + r.Task)
		second = elapsed + " · expires " + expires
		if !r.Ended.IsZero() {
			second += " · ended " + r.Ended.Local().Format("15:04:05")
		}
		if r.Session != "" {
			second = components.Across(m.width, second, "session "+shortActivityID(r.Session))
		}
		id := shortActivityID(r.ID)
		if r.GrantID != "" && m.width >= 50 && m.task == nil {
			id += " · grant " + shortActivityID(r.GrantID)
		}
		first = components.Across(m.width, ansi.Truncate(first, m.width-ansi.StringWidth(id)-2, "…"), id)
	}
	status := m.notice
	if receipt := r.Receipt; receipt.Files > 0 {
		counts := activityCount(receipt.Files, "file") + " · " + activityCount(receipt.Rows, "row")
		if receipt.Files > 1 {
			counts += " each"
		}
		state := "complete"
		if receipt.Truncated {
			state = "truncated"
		}
		masking := activityCount(receipt.Masked, "masked column")
		second = "Export · " + counts + " · " + masking + " · " + state
		if ansi.StringWidth(second) > m.width {
			first, second = counts, state+" · "+masking
		}
	}
	if a := m.confirm; a != nil {
		id := shortActivityID(a.row.ID)
		status = "Cancel request " + id + "?"
		if a.revoke {
			status = "Revoke grant " + id + "?"
		}
		hint = "y confirm · Esc or n back"
	} else if status == "" && r.ID != "" {
		rows, cursor := m.selection()
		status = components.Across(m.width, render.Cell(r.Status), fmt.Sprintf("%d / %d", *cursor+1, len(rows)))
	}
	return []string{first, m.paint(second, theme.Active.Muted, false), m.paint(status, theme.Active.Warning, m.confirm != nil), hint}
}

func activityCount(n int, label string) string {
	if n != 1 {
		label += "s"
	}
	return fmt.Sprintf("%d %s", n, label)
}

func (m *activityView) View() tea.View {
	if m.detail != nil {
		return m.detail.View()
	}
	v := tea.View{AltScreen: true}
	if m.width <= 0 || m.height <= 0 {
		return v
	}
	if m.small() {
		v.Content = ansi.Truncate("q quit · resize to 28 × 8", m.width, "…")
		return v
	}
	lines := []string{m.heading(), m.tabs()}
	rows, cursor := m.selection()
	if len(rows) == 0 {
		message, hint := m.empty()
		lines = append(lines, message, m.paint(hint, theme.Active.Muted, false))
	} else {
		lines = append(lines, m.line(activity.Record{}, true, false))
		idx := *cursor
		start := max(0, idx-m.pageSize()+1)
		for i := start; i < min(len(rows), start+m.pageSize()); i++ {
			lines = append(lines, m.line(rows[i], false, i == idx))
		}
	}
	for len(lines) < m.pageSize()+3 {
		lines = append(lines, "")
	}
	if m.height >= 12 {
		lines = append(lines, m.paint(strings.Repeat("─", m.width), theme.Active.Muted, false))
	}
	lines = append(lines, m.footer()...)
	for i, line := range lines {
		lines[i] = ansi.Truncate(line, m.width, "…")
	}
	v.Content = strings.Join(lines, "\n")
	return v
}
