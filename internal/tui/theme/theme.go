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
	Primary:   lipgloss.Color("#7C3AED"),
	Secondary: lipgloss.Color("#06B6D4"),
	Success:   lipgloss.Color("#10B981"),
	Warning:   lipgloss.Color("#F59E0B"),
	Error:     lipgloss.Color("#EF4444"),
	Muted:     lipgloss.Color("#6B7280"),
	Bg:        lipgloss.Color("#1F2937"),
	Fg:        lipgloss.Color("#F9FAFB"),
	Border:    lipgloss.Color("#374151"),
	Selected:  lipgloss.Color("#4C1D95"),
}

var lightTheme = Theme{
	Name:      Light,
	Primary:   lipgloss.Color("#6D28D9"),
	Secondary: lipgloss.Color("#0891B2"),
	Success:   lipgloss.Color("#059669"),
	Warning:   lipgloss.Color("#D97706"),
	Error:     lipgloss.Color("#DC2626"),
	Muted:     lipgloss.Color("#9CA3AF"),
	Bg:        lipgloss.Color("#F9FAFB"),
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
