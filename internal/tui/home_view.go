package tui

import (
	"fmt"
	"strconv"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/theme"
	"github.com/lealencar/lazydb/internal/tui/components"
)

// Rendering and mouse navigation share the same viewport, including after
// resize. Keep the active target and the selected action visible at 32x12.
type homeLayout struct {
	top, left, width, tabs, list, rows, start int
	summary                                   int
	shortcuts                                 string
}

func (m Model) homeLayout() homeLayout {
	h := m.home
	width := min(84, m.width-2)
	l := homeLayout{width: width, left: (m.width - width) / 2, shortcuts: "c Connections  s Demo"}
	if width < 40 {
		l.shortcuts = "c Connect  s Demo"
	}
	gap := 0
	if m.height >= 18 {
		gap = 1
	}
	if h.overview != nil {
		l.summary = 1
		if width < 72 {
			l.summary = 3
		}
	}
	// Keep short lists compact. Filtering never moves the section strip.
	chrome := 6 + 3*gap + l.summary
	l.rows = min(max(6, len(h.items)), m.height-chrome)
	l.top = (m.height - chrome - l.rows) / 2
	l.tabs = l.top + 2 + gap
	l.list = l.tabs + 2 + gap + l.summary
	l.start = max(0, min(h.row-l.rows/2, len(h.matches)-l.rows))
	return l
}

func (h *homeScreen) summaryLines(l homeLayout, lines []string) {
	o := h.overview
	if o == nil {
		return
	}
	values := []string{strconv.Itoa(len(o.stars)), o.pendingStatus(), o.reports.status}
	for i, label := range []string{"Starred", "Pending", "Reports"} {
		key := string("fpr"[i])
		if h.shortcut == key {
			key = "[" + key + "]"
		}
		cell := components.Title(key+" ") + label + " " + components.Muted(values[i])
		if l.summary == 1 {
			cell = ansi.Truncate(cell, l.width/3-1, "…")
			lines[l.tabs+1] += cell + strings.Repeat(" ", l.width/3-ansi.StringWidth(cell))
		} else {
			lines[l.tabs+1+i] = cell
		}
	}
}

func (h *homeScreen) tabs(width int) (string, []tabHit) {
	var labels []string
	var hits []tabHit
	x := 0
	for i, name := range h.sections {
		label := components.Muted(" " + name + " ")
		if i == h.section {
			label = components.Title("[" + name + "]")
		}
		labels = append(labels, label)
		end := x + ansi.StringWidth(label)
		hits = append(hits, tabHit{x, end, i})
		x = end + 1
	}
	if x-1 <= width {
		return strings.Join(labels, " "), hits
	}
	// Both ends of the compact section strip are clickable.
	pos := fmt.Sprintf("%d/%d", h.section+1, len(labels))
	label := components.Across(width-4, labels[h.section], components.Muted(pos))
	return components.Title("< ") + label + components.Title(" >"), []tabHit{{0, 2, h.section - 1}, {width - 2, width, h.section + 1}}
}

func (m Model) homeContext(width int) string {
	switch {
	case m.dsn == db.DemoDSN && m.profileName == "":
		return components.Muted("Active  Demo · read only")
	case m.hasTarget():
		return m.activeClientLine(width)
	case len(m.cfg.Connections) == 0:
		return components.Muted("No saved profiles yet")
	default:
		return components.Muted("Choose a profile to connect")
	}
}

func (h *homeScreen) filterLine(width int) string {
	count := len(h.matches)
	pos := fmt.Sprintf("%d/%d", min(h.row+1, count), count)
	name := h.sections[h.section]
	switch h.shortcut {
	case "f":
		name = "starred"
	case "p":
		name = "reviews"
	case "r":
		name = "outcomes"
	}
	text := components.Muted("Filter " + strings.ToLower(name))
	if h.filtering {
		room := width - len(pos) - 5
		text = ansi.TruncateLeft(h.filter, max(0, ansi.StringWidth(h.filter)-room), "…") + components.Title(theme.Symbol("▏", "_"))
	}
	return components.Across(width, components.Title("/ ")+text, components.Muted(pos))
}

func (e homeItem) line(width int, selected, starred bool) string {
	mark := "  "
	if selected {
		mark = components.Title(theme.Symbol("› ", "> "))
	}
	if starred {
		mark += components.Title("* ")
	}
	if e.production {
		mark += lipgloss.NewStyle().Foreground(theme.Active.Warning).Bold(theme.Bold).Render("PROD ")
	}
	detail := ansi.Truncate(e.detail, width/3, "…")
	room := width - ansi.StringWidth(mark) - ansi.StringWidth(detail) - 2
	title := ansi.Truncate(e.title, room, "…")
	if e.client != "" && e.title == "" {
		title = ansi.Truncate(e.client, room, "…")
	} else if e.client != "" {
		title = clientIdentity(e.client, e.title, room)
	}
	if selected {
		title = lipgloss.NewStyle().Bold(theme.Bold).Render(title)
	}
	line := components.Across(width, mark+title, components.Muted(detail))
	if selected {
		return components.Surface(width, 1, theme.Active.Selected, line)
	}
	return line
}

func (m Model) homeHint() string {
	h := m.home
	if h.note != "" {
		return components.Title("! ") + h.note
	}
	if h.cancel != nil {
		return components.Muted("Reading local entries…")
	}
	if len(h.matches) == 0 {
		if h.filtering {
			return components.Muted("ctrl+u clear   esc cancel")
		}
		if h.shortcut == "p" && h.overview.pending.status == "off" {
			return components.Muted("Opt in with LAZYDB_ACTIVITY=1")
		}
		if h.shortcut == "r" && h.overview.reports.status == "off" {
			return components.Muted("Set home_receipts in config")
		}
		return components.Muted("tab next section")
	}
	e := h.matches[h.row]
	if h.overview != nil && e.client != "" && e.action == "profile" {
		star := "star"
		if h.overview.stars[e.client] {
			star = "unstar"
		}
		if m.width < 52 {
			return components.Title("enter ") + "connect  ^S " + star
		}
		return components.Title("enter ") + "connect in a new tab   " + components.Title("ctrl+s ") + star + " client"
	}
	action := "open"
	switch e.action {
	case "":
		return components.Muted("Check config.json")
	case "profile":
		action = "connect in a new tab"
	case "demo":
		action = "open demo with draft"
	case "connect":
		action = "manage connections"
	case "tab":
		action = "resume this tab"
	case "review":
		action = "resume draft review"
	case "notice":
		action = "details"
		if h.shortcut == "p" {
			action = "where to review"
		} else if strings.HasSuffix(h.overview.reports.status, "*") {
			action += "  * partial"
		}
	case "report":
		action = "describe offline"
		if m.homeTarget(e) {
			action = "review report"
		}
	case "snippet", "restore":
		if !m.homeTarget(e) {
			return components.Muted("Open a matching profile first")
		}
		action = "open as a new draft"
	case "bookmarks":
		action = "browse bookmarks"
	case "table":
		action = "check and open"
	}
	return components.Title("enter  ") + action
}

func (m Model) homeView() string {
	h, l := m.home, m.homeLayout()
	lines := make([]string, m.height)
	brand := components.Title("Home")
	if l.width >= 40 {
		brand = components.Muted("lazydb  /  ") + brand
	}
	lines[l.top] = components.Across(l.width, brand, components.Muted(l.shortcuts))
	lines[l.top+1] = ansi.Truncate(m.homeContext(l.width), l.width, "…")
	lines[l.tabs], _ = h.tabs(l.width)
	h.summaryLines(l, lines)
	lines[l.list-1] = h.filterLine(l.width)
	if len(h.matches) == 0 && h.cancel == nil {
		empty := h.empty
		if len(h.items) > 0 {
			empty = "No matches"
		}
		lines[l.list] = components.Muted(empty)
	}
	for i := l.start; i < min(len(h.matches), l.start+l.rows); i++ {
		e := h.matches[i]
		lines[l.list+i-l.start] = e.line(l.width, i == h.row, h.overview != nil && h.overview.stars[e.client])
	}
	footer := m.height - l.top - 1
	lines[footer-1] = m.homeHint()
	move := theme.Symbol("↑↓", "j/k")
	hint := "tab next  " + move + " move  esc back"
	if l.width >= 58 {
		hint = "tab section   " + move + " move   / filter   esc back   q quit"
	}
	if h.filtering {
		hint = theme.Symbol("↑↓", "up/dn") + "  ^U clear  esc cancel"
	}
	lines[footer] = components.Surface(l.width, 1, theme.Active.Bar, components.Muted(hint))
	margin := strings.Repeat(" ", l.left)
	frame := components.Surface(m.width, m.height, theme.Active.Bg, margin+strings.Join(lines, "\n"+margin))
	if h.description != nil {
		return m.renderDialog(h.description, frame)
	}
	return frame
}
