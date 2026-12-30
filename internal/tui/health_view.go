package tui

import (
	"fmt"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/theme"
	"github.com/lealencar/lazydb/internal/tui/components"
)

func (m Model) healthRows() int {
	return max(1, min(15, m.height-8, max(4, len(m.health.panel.rows))))
}

func (r healthRow) fields() (engine, latency, last string) {
	engine, latency, last = r.engine, "-", "-"
	if engine == "" {
		engine = "unknown"
	}
	if r.elapsed > 0 {
		latency = fmt.Sprintf("%dms", r.elapsed.Milliseconds())
		if r.elapsed < time.Millisecond {
			latency = "<1ms"
		}
	}
	if !r.lastOK.IsZero() {
		last = r.lastOK.Format("15:04:05")
	}
	return
}

func (r healthRow) line(width int, focused bool) string {
	prefix := "  "
	style := lipgloss.NewStyle().Foreground(theme.Active.Fg)
	if focused {
		prefix = theme.Symbol("› ", "> ")
		style = style.Background(theme.Active.Selected).Bold(theme.Bold)
	}
	switch {
	case r.name == "":
		prefix += "[-] "
	case r.marked:
		prefix += "[x] "
	default:
		prefix += "[ ] "
	}
	right := r.state
	if width >= 64 {
		engine, latency, last := r.fields()
		right = fmt.Sprintf("%-11s  %-9s  %7s  %8s", engine, r.state, latency, last)
	}
	left := ansi.Truncate(prefix+r.label, width-2-len(right), "…")
	switch r.state {
	case "ok":
		right = lipgloss.NewStyle().Foreground(theme.Active.Success).Render(right)
	case "failed", "timeout", "invalid":
		right = lipgloss.NewStyle().Foreground(theme.Active.Error).Render(right)
	}
	return style.Render(components.Across(width, left, right))
}

func (m Model) healthView() string {
	p := m.health.panel
	width, rows := min(96, m.width-4), m.healthRows()
	title := components.Across(width, components.Title("Connection health"), fmt.Sprintf("%d/%d", min(len(p.visible), p.cursor+1), len(p.visible)))
	filter := "Type to filter"
	if p.filter != "" {
		filter = "/ " + render.Cell(p.filter)
	}
	if width >= 64 {
		filter = components.Across(width, ansi.Truncate(filter, width-43, "…"), fmt.Sprintf("%-11s  %-9s  %7s  %8s", "Engine", "State", "Latency", "Last OK"))
	}
	lines := []string{title, components.Muted(filter)}
	first := max(0, min(p.cursor-rows/2, len(p.visible)-rows))
	for i := first; i < min(len(p.visible), first+rows); i++ {
		lines = append(lines, p.visible[i].line(width, i == p.cursor))
	}
	detail, last := "", ""
	if len(p.visible) == 0 {
		empty := "No matches. Ctrl+U clears"
		if len(p.rows) == 0 {
			empty = "No saved profiles"
		}
		lines = append(lines, empty)
	} else {
		r := p.visible[p.cursor]
		engine, latency, when := r.fields()
		detail = engine + "  ·  " + latency
		if width >= 64 {
			detail = r.label
			if r.state == "invalid" {
				detail = "Check the profile name and settings in config.json"
			}
		}
		if !r.lastOK.IsZero() {
			when = r.lastOK.Format("2006-01-02 15:04:05")
		}
		last = "Last OK  " + when
	}
	for len(lines) < rows+2 {
		lines = append(lines, "")
	}
	action := fmt.Sprintf("space mark   enter check %d", p.selected)
	if p.cancel != nil {
		action = fmt.Sprintf("ctrl+x cancel   %d left", p.running+len(p.queue))
	}
	hint := "ctrl+r reset   esc close"
	if width >= 64 {
		hint = "up/down move   ctrl+u clear filter   " + hint
	}
	lines = append(lines, detail, components.Muted(last), components.Title(action), components.Muted(hint))
	panel := components.Panel(width+4, rows+8, true, strings.Join(lines, "\n"))
	return components.Surface(m.width, m.height, theme.Active.Bg, lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, panel))
}
