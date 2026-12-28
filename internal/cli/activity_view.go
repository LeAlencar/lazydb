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
	return components.Across(m.width, m.paint(title, theme.Active.Primary, true), state)
}

func (m *activityView) tabs() string {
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
		if m.tab == grantsTab {
			r.Tool, elapsed = "TOOLS", "AGE"
		}
	}
	w := m.width - 2
	var cells []string
	if w >= 78 {
		task := (w - 59) / 2
		cells = []string{activityCell(r.Task, task), activityCell(r.Target, w-59-task), activityCell(r.Tool, 16), activityCell(elapsed, 9), activityCell(expires, 8)}
	} else if w >= 48 {
		cells = []string{activityCell(r.Task, w-41), activityCell(r.Tool, 12), activityCell(elapsed, 7)}
	} else {
		cells = []string{activityCell(r.Task, w-18)}
	}
	status := render.Cell(r.Status)
	if !header && !selected {
		switch r.Status {
		case "cancelled", "timeout", "error", "denied", "revoked":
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
		return "No pending reviews", "Requires a local review gate"
	}
	if m.sessions == 0 {
		return "No MCP sessions connected", "Set LAZYDB_ACTIVITY=1 on MCP"
	}
	return "No running requests", "Waiting for a tool call"
}

func shortActivityID(id string) string { return ansi.Truncate(render.Cell(id), 8, "") }

func (m *activityView) footer() []string {
	var first, second string
	action := ""
	switch m.tab {
	case runningTab, reviewTab:
		action = "c cancel"
	case grantsTab:
		action = "r revoke"
	}
	hint := "Tab switch · ↑↓ move"
	if action != "" {
		hint += " · " + action
	}
	if m.width < 40 {
		hint = "Tab ↑↓ " + action
	}
	if m.width >= 66 {
		hint += " · 1–4 tabs · PgUp/PgDn"
	}
	hint = components.Across(m.width, hint, "q quit")
	r := m.selected()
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
		if r.GrantID != "" {
			id += " · grant " + shortActivityID(r.GrantID)
		}
		first = components.Across(m.width, first, id)
	}
	status := m.notice
	if a := m.confirm; a != nil {
		id := shortActivityID(a.row.ID)
		status = "Cancel request " + id + "?"
		if a.revoke {
			status = "Revoke grant " + id + "?"
		}
		hint = "y confirm · Esc or n back"
	} else if status == "" && r.ID != "" {
		status = components.Across(m.width, render.Cell(r.Status), fmt.Sprintf("%d / %d", m.cursor[m.tab]+1, len(m.rows[m.tab])))
	}
	return []string{first, m.paint(second, theme.Active.Muted, false), m.paint(status, theme.Active.Warning, m.confirm != nil), hint}
}

func (m *activityView) View() tea.View {
	v := tea.View{AltScreen: true}
	if m.width <= 0 || m.height <= 0 {
		return v
	}
	if m.small() {
		v.Content = ansi.Truncate("q quit · resize to 28 × 8", m.width, "…")
		return v
	}
	lines := []string{m.heading(), m.tabs()}
	rows := m.rows[m.tab]
	if len(rows) == 0 {
		message, hint := m.empty()
		lines = append(lines, message, m.paint(hint, theme.Active.Muted, false))
	} else {
		lines = append(lines, m.line(activity.Record{}, true, false))
		idx := m.cursor[m.tab]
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
