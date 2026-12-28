package tui

import (
	"fmt"
	"image/color"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/theme"
	"github.com/lealencar/lazydb/internal/tui/components"
)

// Resolve only the sample. Even a draft with identical foreground and
// background must leave navigation, validation and cancel readable.
func (m Model) previewTheme() theme.Theme {
	p := m.themeEditor
	t := theme.Palette(theme.Name(p.draft.Theme))
	if p.draft.Omarchy {
		t = theme.Base()
	} else if p.source() == "auto" && m.lightBackground {
		t = theme.Palette(theme.Light)
	}
	t = t.WithColors(p.draft.Colors)
	if p.editing && config.IsColor(p.input) {
		t = t.WithColors(map[string]string{themeSettings[p.row]: p.input})
	}
	return t
}

func colorLabel(c color.Color) string {
	switch v := c.(type) {
	case nil:
		return "native"
	case color.RGBA:
		return fmt.Sprintf("#%02X%02X%02X", v.R, v.G, v.B)
	default:
		return fmt.Sprintf("ANSI %d", v)
	}
}

func (p *themeEditor) settingsView(t theme.Theme, w, h int) string {
	colors := t.Colors()
	on := map[string]bool{
		"Bold": themeStyleEnabled(p.draft.Bold), "Italic": themeStyleEnabled(p.draft.Italic),
		"Icons": themeStyleEnabled(p.draft.Icons), "Reduce motion": p.draft.ReducedMotion,
	}
	first := max(0, min(p.row-h/2, len(themeSettings)-h))
	var lines []string
	for i := first; i < first+h; i++ {
		if i >= len(themeSettings) {
			lines = append(lines, components.Surface(w, 1, theme.Active.Sidebar, ""))
			continue
		}
		name := themeSettings[i]
		var value string
		switch name {
		case "Palette":
			value = p.source()
			if value == "auto" {
				value += " (" + string(t.Name) + ")"
			}
			value = "< " + value + " >"
		case "Bold", "Italic", "Icons", "Reduce motion":
			value = "[ ] off"
			if on[name] {
				value = "[x] on"
			}
		default:
			c := colors[name]
			value = colorLabel(c)
			if _, ok := p.draft.Colors[name]; ok {
				value = "* " + value
			}
			if p.editing && p.row == i {
				value = p.input + "_"
			}
			if c != nil {
				value += " " + lipgloss.NewStyle().Background(c).Render("  ")
			}
		}
		title, bg := "  "+name, theme.Active.Sidebar
		if i == p.row {
			title, bg = components.Title(theme.Symbol("› ", "> ")+name), theme.Active.Selected
		}
		lines = append(lines, components.Surface(w, 1, bg, " "+components.Across(w-2, title, value)))
	}
	return strings.Join(lines, "\n")
}

// Synthetic, static examples only. The preview never needs a connection or
// a live SQL draft and uses the terminal's normal color downsampling.
func (p *themeEditor) sample(t theme.Theme, w, h int) string {
	style := lipgloss.NewStyle()
	accent := style.Foreground(t.Primary).Bold(themeStyleEnabled(p.draft.Bold))
	muted := style.Foreground(t.Muted).Italic(themeStyleEnabled(p.draft.Italic))
	danger := style.Foreground(t.Error)
	number := style.Foreground(t.Warning)
	success := style.Foreground(t.Success)
	mark := "> "
	if themeStyleEnabled(p.draft.Icons) {
		mark = "› "
	}
	var lines []string
	add := func(bg color.Color, s string) {
		s = ansi.Truncate(s, w, "")
		lines = append(lines, t.Fill(s+strings.Repeat(" ", w-ansi.StringWidth(s)), bg))
	}
	add(t.Bar, " "+components.Across(w-2, danger.Bold(true).Render("PROD")+"  demo / orders", "Preview"))
	if h >= 14 {
		add(t.Bg, "")
		add(t.Bg, " "+accent.Render(mark+"SQL"))
	}
	if h >= 10 {
		add(t.Bg, " "+accent.Render("SELECT")+" id, city, qty  "+muted.Render("-- muted"))
		add(t.Bg, " "+accent.Render("FROM")+" orders "+accent.Render("WHERE")+" qty > "+number.Render("10"))
		if h >= 14 {
			add(t.Bg, " "+accent.Render("AND")+" state = "+success.Render("'paid'"))
			add(t.Bg, "")
		}
	} else {
		add(t.Bg, " "+accent.Render("SELECT")+" "+number.Render("7")+", "+success.Render("'Lyon'")+", "+number.Render("12")+" "+muted.Render("-- muted"))
	}
	if h >= 8 {
		add(t.Bg, style.Foreground(t.Border).Render(strings.Repeat("-", w)))
	}
	if h >= 16 {
		add(t.Bg, " "+accent.Render("Results"))
	}
	add(t.Sidebar, "    id    "+accent.Render(mark+"city")+"       "+style.Foreground(t.Secondary).Render("qty"))
	add(t.Selected, " "+accent.Render(mark)+"  7      "+accent.Reverse(true).Render("Lyon")+"        12")
	if h >= 7 {
		add(t.Bg, "     8      Oslo        "+number.Render("24"))
		add(t.Bg, success.Render(" 2 rows")+muted.Render("   0.4 ms"))
	}
	if h >= 10 {
		add(t.Bg, "")
	}
	if h >= 16 {
		add(t.Bg, " "+number.Render("! Warning")+"  Read only")
	}
	add(t.Bg, " "+danger.Render("! Error")+"  Unknown column")
	for len(lines) < h {
		add(t.Bg, "")
	}
	return strings.Join(lines, "\n")
}

func contrastLabel(t theme.Theme, width int) string {
	c := t.TextContrast()
	if c.Partial && (c.Ratio == 0 || c.Ratio >= 4.5) {
		return "Contrast depends on terminal"
	}
	label := "Contrast"
	if c.Ratio < 4.5 {
		label = "! Low"
	}
	full := fmt.Sprintf("%s %.2f:1  %s on %s", label, c.Ratio, c.Text, c.Surface)
	if len(full) <= width {
		return full
	}
	compact := fmt.Sprintf("%s %.2f %s/%s", label, c.Ratio, c.Text, c.Surface)
	if len(compact) <= width {
		return compact
	}
	return fmt.Sprintf("%s %.2f:1  %s", label, c.Ratio, c.Text)
}

func (m Model) themeEditorView() string {
	w, h, p := min(m.width, 88), min(m.height, len(themeSettings)+4), m.themeEditor
	if w < 68 {
		h = min(m.height, len(themeSettings)+14)
	}
	t := m.previewTheme()
	target := "Base"
	if m.appearanceProfile != "" {
		target = render.Cell(m.appearanceProfile)
	}
	position := fmt.Sprintf("%d/%d", p.row+1, len(themeSettings))
	title := components.Title("Edit theme") + " / " + ansi.Truncate(target, w-17-len(position), "~")
	header := components.Bar(w, title, position)
	var body string
	if w >= 68 {
		left := min(40, w/2)
		body = lipgloss.JoinHorizontal(lipgloss.Top, p.settingsView(t, left, h-4), p.sample(t, w-left, h-4))
	} else {
		rows := min(10, max(5, (h-4)/2))
		body = p.settingsView(t, w, h-4-rows) + "\n" + p.sample(t, w, rows)
	}
	action := "enter toggle"
	if p.row == 0 {
		action = theme.Symbol("←→ palette", "h/l palette")
	} else if p.row <= len(config.ColorRoles) {
		action = "enter edit  d clear"
	}
	help := theme.Symbol("↑↓ move  ", "j/k move  ") + action
	keys := "r reset ctrl+s save esc cancel"
	if p.editing {
		help, keys = "Color  #RRGGBB or ANSI 0-255", "enter apply  ^U clear esc back"
	} else if p.confirm {
		help, keys = "Replace Omarchy palette?", "ctrl+y save  esc back"
	}
	if p.problem != "" {
		help = lipgloss.NewStyle().Foreground(theme.Active.Error).Render(p.problem)
	}
	contrast := components.Bar(w, contrastLabel(t, w-2), "Text target 4.5:1")
	panel := strings.Join([]string{header, body, contrast, components.Bar(w, help, "* override"), components.Bar(w, keys, "")}, "\n")
	return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, panel,
		lipgloss.WithWhitespaceStyle(lipgloss.NewStyle().Background(theme.Active.Bg)))
}
