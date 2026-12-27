package tui

import (
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/theme"
	"github.com/lealencar/lazydb/internal/tui/components"
)

// Reserve two borders, the title, active target, filter and both hint
// lines. Five body rows remain even on a 32 x 12 terminal.
func (m Model) clientSize() (width, rows int) {
	p := m.clients
	height := min(10, max(5, len(p.list.source)))
	if p.stage == clientReview {
		height = 15
	}
	return min(68, m.width-4), max(1, min(height, m.height-7))
}

func (m Model) activeClientLine(width int) string {
	prefix := "Active  "
	if m.pinned(m.workspace) {
		prefix = "Pinned  "
	}
	if m.production {
		prefix += "PROD "
	}
	var target string
	switch {
	case m.profileName != "" && config.ValidateConnectionName(m.profileName) != nil:
		target = "Invalid profile"
	case m.clientName != "":
		target = m.clientIdentity(width - len(prefix))
	case m.profileName != "":
		target = render.Cell(m.profileName)
	case m.dsn != "":
		target = "Temporary target"
	default:
		return components.Muted("No active database")
	}
	return components.Title(prefix) + target
}

func (m Model) clientReviewLines() []string {
	width, _ := m.clientSize()
	c := m.clients.change
	var lines []string
	add := func(text string) {
		lines = append(lines, strings.Split(ansi.Wrap(text, width, ""), "\n")...)
	}
	if c.action == changeGuard {
		add("Profile  " + render.Cell(c.profile))
		add("Client   " + ownerLabel(c.from))
		add("")
		if c.production {
			add("Future tabs may run SQL without review. Open tabs keep their guard, including duplicates and reconnects.")
			add("A protected alias can still require review.")
		} else {
			add("Require SQL review on this profile, including its open tabs and their connected aliases.")
		}
		add("History, saved layouts and pinned tabs stay unchanged.")
		return lines
	}
	add("From   " + ownerLabel(c.from))
	add("To     " + render.Cell(c.to))
	if c.action == renameClient {
		for _, g := range m.cfg.Clients {
			if g.Name != c.from {
				continue
			}
			add(fmt.Sprintf("Profiles %d   Queries %d   Reports %d", len(g.Profiles), len(g.Queries), len(g.Reports)))
			for _, name := range g.Profiles {
				status := ""
				if i, err := m.cfg.Find(name); err != nil || m.cfg.Connections[i].Validate() != nil {
					status = "Unavailable "
				} else if m.cfg.Connections[i].Production {
					status = "PROD "
				}
				add("  " + status + render.Cell(name))
			}
		}
	} else {
		add("Profile  " + render.Cell(c.profile))
	}
	add("")
	add("History and saved layouts stay with the old identity. Earlier drafts won't restore under the new name.")
	add("Open tabs stay pinned to their original client and keep running. Reopen the profile to switch.")
	return lines
}

func (p *clientManager) clientFilter(width int) string {
	list := &p.list
	pos := ""
	prompt, placeholder := "/ ", "Filter"
	if p.stage == clientNameInput {
		prompt, placeholder = "> ", "New client name"
	} else {
		n := len(list.filtered())
		pos = fmt.Sprintf("%d/%d", min(n, list.row+1), n)
	}
	room := width - len(pos) - 5
	text := render.Cell(list.filter)
	query := ansi.TruncateLeft(text, max(0, ansi.StringWidth(text)-room+1), "…") + components.Title(theme.Symbol("▏", "_"))
	if text == "" {
		query += components.Muted(placeholder)
	}
	return components.Across(width, components.Title(prompt)+query, components.Muted(pos))
}

func (p *clientManager) choiceLines(width, rows int) []string {
	list := &p.list
	entries := list.filtered()
	if len(entries) == 0 {
		if len(list.source) == 0 {
			return []string{p.empty}
		}
		return []string{"No matches. Ctrl+U clears"}
	}
	start := max(0, min(list.row-rows/2, len(entries)-rows))
	var lines []string
	for i := start; i < min(len(entries), start+rows); i++ {
		e := entries[i]
		mark := "  "
		style := lipgloss.NewStyle().Foreground(theme.Active.Fg)
		if i == list.row {
			mark = theme.Symbol("› ", "> ")
			style = style.Bold(theme.Bold).Foreground(theme.Active.Primary).Background(theme.Active.Selected)
		}
		detail := ansi.Truncate(e.detail, width/3, "…")
		name := ansi.Truncate(e.title, width-4-ansi.StringWidth(detail), "…")
		lines = append(lines, style.Render(components.Across(width, mark+name, detail)))
	}
	return lines
}

func (m Model) clientManagerView() string {
	p := m.clients
	width, rows := m.clientSize()
	title, info, hint := p.list.title, p.change.action, "enter select   esc back"
	var body []string
	var field string
	switch p.stage {
	case clientReview:
		title, hint = "Review change", "ctrl+y save   esc back"
		field = p.change.action
		if p.change.action == changeGuard {
			field = "PROD off -> on"
			if p.change.production {
				field = "PROD on -> off"
			}
		} else if p.change.production {
			field = "PROD  " + field
		}
		lines := m.clientReviewLines()
		first := min(p.list.row, max(0, len(lines)-rows))
		body = lines[first:min(first+rows, len(lines))]
		info = "Config only"
		if len(lines) > rows {
			info = fmt.Sprintf("up/down scroll  %d-%d/%d", first+1, first+rows, len(lines))
		}
	case clientNameInput:
		title, hint = p.change.action, "enter preview   esc back"
		info = "Public name. Ctrl+U clears"
		field = p.clientFilter(width)
		label := "Client  " + ownerLabel(p.change.from)
		if p.change.action == createClient {
			label = "Profile  " + render.Cell(p.change.profile)
		}
		body = []string{"", label, "", "Names are case-sensitive."}
	default:
		field = p.clientFilter(width)
		body = p.choiceLines(width, rows)
		if p.stage == clientActions {
			info, hint = "No database will open", "enter select   esc close"
		} else if p.stage == clientNames && p.change.action == moveProfile {
			info = "Profile  " + render.Cell(p.change.profile)
		}
		if width >= 54 {
			hint = "up/down move   ctrl+u clear   " + hint
		} else {
			hint = strings.Replace(hint, "enter select", "up/down  enter", 1)
		}
	}
	lines := []string{components.Title(title), m.activeClientLine(width), field}
	lines = append(lines, body...)
	for len(lines) < rows+3 {
		lines = append(lines, "")
	}
	status := components.Muted(info)
	if p.list.note != "" {
		status = components.Title(p.list.note)
	}
	if p.problem != "" {
		status = lipgloss.NewStyle().Foreground(theme.Active.Error).Render("! " + p.problem)
	}
	lines = append(lines, status, components.Muted(hint))
	panel := components.Panel(width+4, rows+7, true, strings.Join(lines, "\n"))
	// Keep connection details, SQL and results completely out of the view.
	return components.Surface(m.width, m.height, theme.Active.Bg, lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, panel))
}
