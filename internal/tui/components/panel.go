package components

import (
	"image/color"
	"strings"

	"charm.land/bubbles/v2/textinput"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/lealencar/lazydb/internal/theme"
)

// Surface clips each line before applying its background. Never let a long
// identifier wrap and shift another row's keyboard or mouse coordinates.
func Surface(w, h int, bg color.Color, content string) string {
	if w < 1 || h < 1 {
		return ""
	}
	lines := strings.SplitN(content, "\n", h+1)
	lines = lines[:min(len(lines), h)]
	for len(lines) < h {
		lines = append(lines, "")
	}
	for i, line := range lines {
		line = ansi.Truncate(line, w, "…")
		lines[i] = theme.Fill(line+strings.Repeat(" ", max(0, w-ansi.StringWidth(line))), bg)
	}
	return strings.Join(lines, "\n")
}

func Bar(w int, left, right string) string {
	return Surface(w, 1, theme.Active.Bar, " "+Across(w-2, left, right))
}

// Panel is reserved for dialogs. The workspace itself uses flat surfaces.
func Panel(w, h int, focused bool, content string) string {
	if w < 5 || h < 3 {
		return ""
	}
	t := theme.Active
	edge := t.Bar
	if focused {
		edge = t.Primary
	}
	line := lipgloss.NewStyle().Foreground(edge).Render(strings.Repeat(theme.Symbol("─", "-"), w))
	body := Surface(w-4, h-2, t.Sidebar, content)
	return line + "\n" + Surface(w, h-2, t.Sidebar, "  "+strings.ReplaceAll(body, "\n", "\n  ")) + "\n" + line
}

func Muted(s string) string {
	return lipgloss.NewStyle().Foreground(theme.Active.Muted).Render(s)
}

func Title(s string) string {
	return lipgloss.NewStyle().Bold(theme.Bold).Foreground(theme.Active.Primary).Render(s)
}

// Across keeps a secondary label aligned to the right if it fits.
func Across(width int, left, right string) string {
	gap := width - ansi.StringWidth(left) - ansi.StringWidth(right)
	if gap < 2 || right == "" {
		return ansi.Truncate(left, max(1, width), "…")
	}
	return left + strings.Repeat(" ", gap) + right
}

// StyleFilter keeps both catalog and connection searches on the active palette.
func StyleFilter(input *textinput.Model) {
	t := theme.Active
	styles := input.Styles()
	styles.Cursor.Color = t.Primary
	for _, state := range []*textinput.StyleState{&styles.Focused, &styles.Blurred} {
		state.Prompt = lipgloss.NewStyle().Foreground(t.Primary).Bold(theme.Bold)
		state.Text = lipgloss.NewStyle().Foreground(t.Fg)
		state.Placeholder = lipgloss.NewStyle().Foreground(t.Muted)
	}
	input.SetStyles(styles)
}
