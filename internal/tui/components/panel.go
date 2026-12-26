package components

import (
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/lealencar/lazydb/internal/theme"
)

// Panel takes outer dimensions, including the border and one cell of padding.
func Panel(w, h int, focused bool, content string) string {
	if w < 5 || h < 3 {
		return ""
	}
	border := theme.Active.Border
	if focused {
		border = theme.Active.Primary
	}
	style := lipgloss.NewStyle().Width(w).Height(h).Border(lipgloss.RoundedBorder()).BorderForeground(border).Padding(0, 1)
	lines := strings.Split(content, "\n")
	lines = lines[:min(len(lines), h-2)]
	for i, line := range lines {
		lines[i] = ansi.Truncate(line, w-4, "…")
	}
	return style.Render(strings.Join(lines, "\n"))
}

func Muted(s string) string {
	return lipgloss.NewStyle().Foreground(theme.Active.Muted).Render(s)
}

func Title(s string) string {
	return lipgloss.NewStyle().Bold(true).Foreground(theme.Active.Primary).Render(s)
}

// Across keeps a secondary label aligned to the right if it fits.
func Across(width int, left, right string) string {
	gap := width - ansi.StringWidth(left) - ansi.StringWidth(right)
	if gap < 2 || right == "" {
		return ansi.Truncate(left, max(1, width), "…")
	}
	return left + strings.Repeat(" ", gap) + right
}
