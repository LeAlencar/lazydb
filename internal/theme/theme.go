package theme

import (
	"image/color"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/lealencar/lazydb/internal/config"
)

type Name string

const (
	Dark     Name = "dark"
	Light    Name = "light"
	Terminal Name = "terminal"
)

type Theme struct {
	Name                                          Name
	Primary, Secondary, Success, Warning, Error   color.Color
	Muted, Bg, Fg, Border, Selected, Bar, Sidebar color.Color
}

// IsDark selects widget defaults. Terminal keeps its existing native styling.
func (t Theme) IsDark() bool { return t.Name != Light && t.Name != Terminal }

var darkTheme = Theme{
	Name:    Dark,
	Primary: lipgloss.Color("#81E6C3"), Secondary: lipgloss.Color("#98B9F6"),
	Success: lipgloss.Color("#81E6C3"), Warning: lipgloss.Color("#EECB91"),
	Error: lipgloss.Color("#FF939C"), Muted: lipgloss.Color("#99ABB9"),
	Bg: lipgloss.Color("#101418"), Fg: lipgloss.Color("#E2E8ED"),
	Border: lipgloss.Color("#51606C"), Selected: lipgloss.Color("#1D3937"),
	Bar: lipgloss.Color("#20272F"), Sidebar: lipgloss.Color("#161B21"),
}

var lightTheme = Theme{
	Name:    Light,
	Primary: lipgloss.Color("#006657"), Secondary: lipgloss.Color("#2852A5"),
	Success: lipgloss.Color("#006657"), Warning: lipgloss.Color("#904D08"),
	Error: lipgloss.Color("#BA193C"), Muted: lipgloss.Color("#485F6C"),
	Bg: lipgloss.Color("#FCFDFE"), Fg: lipgloss.Color("#15232A"),
	Border: lipgloss.Color("#9AABB4"), Selected: lipgloss.Color("#C6E9E2"),
	Bar: lipgloss.Color("#E0E8ED"), Sidebar: lipgloss.Color("#F2F6F8"),
}

// Use the terminal's native foreground, background and ANSI palette. In
// particular, leave the canvas unpainted for transparent terminal themes.
var terminalTheme = Theme{
	Name:    Terminal,
	Primary: lipgloss.Color("6"), Secondary: lipgloss.Color("4"),
	Success: lipgloss.Color("2"), Warning: lipgloss.Color("3"),
	Error: lipgloss.Color("1"), Muted: lipgloss.Color("7"),
	Border: lipgloss.Color("8"), Selected: lipgloss.Color("8"),
	Bar: lipgloss.Color("0"),
}

var (
	revision            uint64
	base                = darkTheme
	Active              = darkTheme
	Bold, Italic, Icons = true, true, true
	overrides           map[string]string
)

// Configure returns true when the user overrode background detection.
func Configure(a config.Appearance) bool {
	Bold = a.Bold == nil || *a.Bold
	Italic = a.Italic == nil || *a.Italic
	Icons = a.Icons == nil || *a.Icons
	if a.Omarchy {
		if t, ok := omarchyTheme(); ok {
			overrides = a.Colors
			apply(t)
			return true
		}
	}
	overrides = a.Colors
	name := Name(a.Theme)
	Set(name)
	return Active.Name == name
}

// Revision identifies the applied palette, including user overrides.
func Revision() uint64 { return revision }

// Base returns the resolved palette before overrides, including colors read
// from an external palette when the current appearance was applied.
func Base() Theme { return base }

func Set(name Name) {
	apply(Palette(name))
}

// Palette returns a built-in palette without changing the active appearance.
func Palette(name Name) Theme {
	t := darkTheme
	switch name {
	case Light:
		t = lightTheme
	case Terminal:
		t = terminalTheme
	default:
		for _, preset := range Presets {
			if name == preset.Name {
				t = preset.Theme
				break
			}
		}
	}
	return t
}

func apply(t Theme) {
	base = t
	Active = t.WithColors(overrides)
	revision++
}

func (t *Theme) fields() map[string]*color.Color {
	return map[string]*color.Color{
		"accent": &t.Primary, "secondary": &t.Secondary, "background": &t.Bg, "foreground": &t.Fg,
		"sidebar": &t.Sidebar, "bar": &t.Bar, "selection": &t.Selected, "muted": &t.Muted,
		"error": &t.Error, "warning": &t.Warning, "success": &t.Success, "border": &t.Border,
	}
}

func (t Theme) WithColors(overrides map[string]string) Theme {
	fields := t.fields()
	for k, v := range overrides {
		if f := fields[k]; f != nil {
			*f = lipgloss.Color(v)
		}
	}
	return t
}

func (t Theme) Colors() map[string]color.Color {
	colors := make(map[string]color.Color)
	for name, field := range t.fields() {
		colors[name] = *field
	}
	return colors
}

func Symbol(icon, fallback string) string {
	if Icons {
		return icon
	}
	return fallback
}

func Toggle() Name {
	if Active.IsDark() {
		Set(Light)
	} else {
		Set(Dark)
	}
	return Active.Name
}

// Fill restores the surface colors after each nested Lip Gloss style reset.
// Each line remains self-contained for horizontal joins and overlays.
func Fill(line string, bg color.Color) string {
	return Active.Fill(line, bg)
}

func (t Theme) Fill(line string, bg color.Color) string {
	var base ansi.Style
	if t.Fg != nil {
		base = base.ForegroundColor(t.Fg)
	}
	if bg != nil {
		base = base.BackgroundColor(bg)
	}
	if len(base) == 0 {
		return line
	}
	start := base.String()
	return start + strings.ReplaceAll(line, ansi.ResetStyle, ansi.ResetStyle+start) + ansi.ResetStyle
}
