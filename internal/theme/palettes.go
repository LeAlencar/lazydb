package theme

import "charm.land/lipgloss/v2"

// Presets are ordered for the appearance selector. Selections and dimmer
// accents are tuned so even comments remain readable over selected SQL.
var Presets = []struct {
	Label string
	Theme
}{
	{"Catppuccin Mocha", Theme{
		Name:    "catppuccin",
		Primary: lipgloss.Color("#CBA6F7"), Secondary: lipgloss.Color("#89B4FA"),
		Success: lipgloss.Color("#A6E3A1"), Warning: lipgloss.Color("#FAB387"),
		Error: lipgloss.Color("#F38BA8"), Muted: lipgloss.Color("#A6ADC8"),
		Bg: lipgloss.Color("#1E1E2E"), Fg: lipgloss.Color("#CDD6F4"),
		Border: lipgloss.Color("#8C91A9"), Selected: lipgloss.Color("#3C3D52"),
		Bar: lipgloss.Color("#11111B"), Sidebar: lipgloss.Color("#181825"),
	}},
	{"Tokyo Night", Theme{
		Name:    "tokyo-night",
		Primary: lipgloss.Color("#7AA2F7"), Secondary: lipgloss.Color("#BB9AF7"),
		Success: lipgloss.Color("#9ECE6A"), Warning: lipgloss.Color("#E0AF68"),
		Error: lipgloss.Color("#F7768E"), Muted: lipgloss.Color("#A9B1D6"),
		Bg: lipgloss.Color("#1A1B26"), Fg: lipgloss.Color("#C0CAF5"),
		Border: lipgloss.Color("#8189AC"), Selected: lipgloss.Color("#2D3651"),
		Bar: lipgloss.Color("#24283B"), Sidebar: lipgloss.Color("#16161E"),
	}},
	{"Gruvbox Dark", Theme{
		Name:    "gruvbox",
		Primary: lipgloss.Color("#FABD2F"), Secondary: lipgloss.Color("#99C5B6"),
		Success: lipgloss.Color("#B8BB26"), Warning: lipgloss.Color("#FE913B"),
		Error: lipgloss.Color("#FF8C78"), Muted: lipgloss.Color("#BDAE93"),
		Bg: lipgloss.Color("#282828"), Fg: lipgloss.Color("#EBDBB2"),
		Border: lipgloss.Color("#9B8C7D"), Selected: lipgloss.Color("#483E36"),
		Bar: lipgloss.Color("#32302F"), Sidebar: lipgloss.Color("#1D2021"),
	}},
	{"Nord", Theme{
		Name:    "nord",
		Primary: lipgloss.Color("#8FCDDC"), Secondary: lipgloss.Color("#B5C8F0"),
		Success: lipgloss.Color("#AFCD97"), Warning: lipgloss.Color("#EBCB8B"),
		Error: lipgloss.Color("#FFA6AF"), Muted: lipgloss.Color("#B4BDCF"),
		Bg: lipgloss.Color("#2E3440"), Fg: lipgloss.Color("#ECEFF4"),
		Border: lipgloss.Color("#949FB4"), Selected: lipgloss.Color("#434C5E"),
		Bar: lipgloss.Color("#363D4D"), Sidebar: lipgloss.Color("#272C36"),
	}},
}
