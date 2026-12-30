package tui

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/theme"
	"github.com/lealencar/lazydb/internal/tui/components"
)

func (i agentInbox) mode() string {
	if i.listener != nil {
		return "Listening"
	}
	return "Status only"
}

func (p *agentPanel) pathVisible(width, height int) bool {
	return len(strconv.QuoteToASCII(*p.directory)) <= (width-4)*(height-8)
}

func (p *agentPanel) directoryView(width, height int) string {
	lines := []string{
		components.Title("Agent Inbox / Start listener"),
		"Private absolute directory",
		"Active until stopped or quit",
		"",
	}
	path := strconv.QuoteToASCII(*p.directory)
	for len(path) > 0 && len(lines) < height-4 {
		n := min(width-4, len(path))
		lines = append(lines, path[:n])
		path = path[n:]
	}
	for len(lines) < height-4 {
		lines = append(lines, "")
	}
	note, hint := p.notice, "Enter listen   Esc cancel"
	if !p.pathVisible(width, height) {
		note, hint = "Resize to see full path", "^U clear   Esc cancel"
	}
	lines = append(lines, note, components.Title(hint))
	return components.Panel(width, height, true, strings.Join(lines, "\n"))
}

func (r agentRow) shortID() string {
	return ansi.Truncate(render.Cell(r.call.ID), 8, "")
}

// No request text, profile, nonce, session or directory in list rows.
// Only the private single-request view can show the contents of a call.
func (r agentRow) label(width int) string {
	mode, tool := "Status", render.Cell(r.call.Tool)
	extra := r.shortID()
	if r.request != nil {
		mode, tool = "Local", r.request.Tool
		extra = r.request.Deadline.Local().Format("15:04:05")
	}
	return components.Across(width, fmt.Sprintf("%-6s  %s", mode, tool), components.Muted(extra))
}

func (i agentInbox) view(width, height int) string {
	p := i.panel
	if p.directory != nil {
		return p.directoryView(width, height)
	}
	if p.detail != nil {
		return components.Surface(width, height, theme.Active.Bg, p.detail.View().Content)
	}
	w := width - 4
	status := fmt.Sprintf("%d pending", len(p.rows))
	if p.more {
		status = fmt.Sprintf("%d+ pending", len(p.rows))
	}
	if p.loading {
		status = "Reading activity..."
	} else if p.unavailable {
		status = "Activity unavailable"
	}
	lines := []string{
		components.Across(w, components.Title("Agent Inbox"), i.mode()),
		components.Across(w, status, components.Muted("j/k move")),
	}
	count := height - 8
	first := max(0, min(p.cursor-count/2, len(p.rows)-count))
	for n := first; n < min(len(p.rows), first+count); n++ {
		label := p.rows[n].label(w - 2)
		if n == p.cursor {
			label = components.Title("> " + label)
		} else {
			label = "  " + label
		}
		lines = append(lines, label)
	}
	if len(p.rows) == 0 && !p.loading {
		message, hint := "No pending reviews", "Set LAZYDB_ACTIVITY=1 on MCP"
		if p.unavailable {
			message, hint = "Published status unknown", "Check private permissions"
		}
		if i.listener != nil {
			hint = "MCP --require-approval DIR"
		}
		lines = append(lines, message, components.Muted(hint))
	}
	for len(lines) < height-6 {
		lines = append(lines, "")
	}
	row := p.selected()
	description, actions := "", ""
	if row.request != nil {
		description = "Review by " + row.request.Deadline.Local().Format("15:04:05")
		actions = "v review"
	} else if row.call.ID != "" {
		description = "Published only"
	}
	if row.call.ID != "" {
		description = components.Across(w, description, row.shortID())
		actions = strings.TrimSpace(actions + "   c cancel")
	}
	endpoint := "l listen"
	if i.listener != nil {
		endpoint = "s stop listener"
	}
	note, hint := p.notice, components.Across(w, endpoint, "Esc back")
	switch {
	case p.confirm != nil:
		note, hint = "Cancel call "+p.confirm.shortID()+"?", "y confirm   Esc back"
	case p.stopping:
		note, hint = "Stop and withdraw all?", "y confirm   Esc back"
	}
	lines = append(lines, description, components.Title(actions), note, components.Muted(hint))
	return components.Panel(width, height, true, strings.Join(lines, "\n"))
}
