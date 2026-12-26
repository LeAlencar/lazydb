package theme

import (
	"image/color"

	"charm.land/lipgloss/v2"
)

// Name identifies a color theme.
type Name int

const (
	Dark Name = iota
	Light
)

// Theme holds all color values for a theme.
type Theme struct {
	Name      Name
	Primary   color.Color
	Secondary color.Color
	Success   color.Color
	Warning   color.Color
	Error     color.Color
	Muted     color.Color
	Bg        color.Color
	Fg        color.Color
	Border    color.Color
	Selected  color.Color
}

var darkTheme = Theme{
	Name:      Dark,
	Primary:   lipgloss.Color("#B59CFF"),
	Secondary: lipgloss.Color("#65D7E6"),
	Success:   lipgloss.Color("#6EDBA7"),
	Warning:   lipgloss.Color("#F4C982"),
	Error:     lipgloss.Color("#FF8496"),
	Muted:     lipgloss.Color("#96A4BC"),
	Bg:        lipgloss.Color("#1B2232"),
	Fg:        lipgloss.Color("#E8EEF8"),
	Border:    lipgloss.Color("#48536C"),
	Selected:  lipgloss.Color("#38345C"),
}

var lightTheme = Theme{
	Name:      Light,
	Primary:   lipgloss.Color("#6D28D9"),
	Secondary: lipgloss.Color("#006E87"),
	Success:   lipgloss.Color("#047452"),
	Warning:   lipgloss.Color("#A75405"),
	Error:     lipgloss.Color("#DC2626"),
	Muted:     lipgloss.Color("#596680"),
	Bg:        lipgloss.Color("#E8EEF8"),
	Fg:        lipgloss.Color("#111827"),
	Border:    lipgloss.Color("#D1D5DB"),
	Selected:  lipgloss.Color("#DDD6FE"),
}

// Active is the current active theme. Components read from this.
var Active = darkTheme

// Toggle switches between dark and light themes and returns the new theme name.
func Toggle() Name {
	if Active.Name == Dark {
		Active = lightTheme
	} else {
		Active = darkTheme
	}
	return Active.Name
}
