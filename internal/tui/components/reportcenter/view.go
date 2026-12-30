package reportcenter

import (
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/lealencar/lazydb/internal/theme"
	"github.com/lealencar/lazydb/internal/tui/components"
)

// At 32x12 reserve two rows for results and three for the selection.
// Taller screens also show the time, formats and full schedule context.
func pageSize(height int) int {
	return max(2, height-13)
}

func (m Model) View(width, height int, identity string, required int, loading bool) string {
	w := width - 4
	status := fmt.Sprintf("%d/%d", min(m.row+1, len(m.matches)), len(m.matches))
	if loading {
		status = "Loading…"
	}
	tabs := []string{"Templates", "Receipts", "Schedules"}
	tabs[m.tab] = "[" + tabs[m.tab] + "]"
	head := strings.Join(tabs, "   ")
	if ansi.StringWidth(head)+10 > w {
		head = tabs[m.tab]
	}
	input := ansi.TruncateLeft(m.filter, max(0, ansi.StringWidth(m.filter)-w+4), "…")
	input += components.Title(theme.Symbol("▏", "_"))
	if m.filter == "" {
		input += components.Muted("Filter  ^R reload ^D info")
	}
	lines := []string{
		components.Across(w, components.Title("Report Center"), status),
		identity,
		components.Across(w, components.Title(head), components.Muted("tab next")),
		components.Title("/ ") + input,
	}
	rows := pageSize(height)
	first := max(0, min(m.row-rows/2, len(m.matches)-rows))
	for n := first; n < min(first+rows, len(m.matches)); n++ {
		i := m.matches[n]
		label := i.title
		if w >= 54 {
			label = components.Across(w-2, ansi.Truncate(label, w/2-2, "…"), ansi.Truncate(i.summary, w/2-2, "…"))
		}
		label = ansi.Truncate(label, w-2, "…")
		if n == m.row {
			highlight := lipgloss.NewStyle().Foreground(theme.Active.Fg).Background(theme.Active.Selected).Bold(theme.Bold)
			label = highlight.Render(theme.Symbol("› ", "> ") + label)
		} else {
			label = "  " + label
		}
		lines = append(lines, label)
	}
	action := "review"
	hint := "ctrl+u clear   esc close"
	if i := m.Selected(); i != nil {
		for len(lines) < 4+rows {
			lines = append(lines, "")
		}
		// On a short terminal keep the outcome and masks above the fold.
		if len(i.details) <= height-4-len(lines) {
			lines = append(lines, components.Title(i.heading(required)))
		}
		lines = append(lines, i.details...)
		if !i.CanReview {
			action = "info"
		} else if m.tab != templates && w >= 32 {
			action = "new review"
		}
		hint = "enter " + action + "   esc close"
		if i.Receipt != nil && i.Receipt.HasPaths() {
			hint = "enter " + action + "  ^P paths  esc"
		}
	} else {
		empty := m.data[m.tab].empty
		switch {
		case loading:
			empty = "Loading local metadata…"
		case len(m.data[m.tab].items) > 0:
			empty = "No matches\nCtrl+U clears the filter"
		}
		lines = append(lines, strings.Split(empty, "\n")...)
	}
	for len(lines) < height-3 {
		lines = append(lines, "")
	}
	if loading {
		hint = "esc close"
	}
	help := "up/down move   ctrl+u clear   ctrl+r reload   ctrl+d info"
	if len(hint)+len(help)+2 > w {
		help = "^U clear  ^R reload  ^D info"
	}
	hint = components.Across(w, hint, help)
	lines = append(lines[:height-3], components.Muted(hint))
	return components.Panel(width, height, true, strings.Join(lines, "\n"))
}
