package tui

import "charm.land/lipgloss/v2"

// Color palette (used for Styles struct initialization with dark theme defaults)
var (
	colorPrimary   = lipgloss.Color("#7C3AED") // purple
	colorSecondary = lipgloss.Color("#06B6D4") // cyan
	colorSuccess   = lipgloss.Color("#10B981") // green
	colorWarning   = lipgloss.Color("#F59E0B") // amber
	colorError     = lipgloss.Color("#EF4444") // red
	colorMuted     = lipgloss.Color("#6B7280") // gray
	colorBg        = lipgloss.Color("#1F2937") // dark bg
	colorFg        = lipgloss.Color("#F9FAFB") // light fg
	colorBorder    = lipgloss.Color("#374151") // border gray
	colorSelected  = lipgloss.Color("#4C1D95") // selected row
)

// Styles holds all application-wide lipgloss styles.
var Styles = struct {
	// Layout
	App       lipgloss.Style
	Sidebar   lipgloss.Style
	MainPanel lipgloss.Style
	StatusBar lipgloss.Style

	// Text
	Title    lipgloss.Style
	Subtitle lipgloss.Style
	Muted    lipgloss.Style
	Error    lipgloss.Style
	Success  lipgloss.Style

	// Interactive
	Selected    lipgloss.Style
	Focused     lipgloss.Style
	Unfocused   lipgloss.Style
	ActiveTab   lipgloss.Style
	InactiveTab lipgloss.Style
}{
	App: lipgloss.NewStyle().
		Background(colorBg).
		Foreground(colorFg),

	Sidebar: lipgloss.NewStyle().
		BorderStyle(lipgloss.RoundedBorder()).
		BorderForeground(colorBorder).
		Padding(0, 1),

	MainPanel: lipgloss.NewStyle().
		BorderStyle(lipgloss.RoundedBorder()).
		BorderForeground(colorBorder).
		Padding(0, 1),

	StatusBar: lipgloss.NewStyle().
		Background(colorBg).
		Foreground(colorMuted).
		Padding(0, 1),

	Title: lipgloss.NewStyle().
		Bold(true).
		Foreground(colorPrimary),

	Subtitle: lipgloss.NewStyle().
		Foreground(colorSecondary),

	Muted: lipgloss.NewStyle().
		Foreground(colorMuted),

	Error: lipgloss.NewStyle().
		Foreground(colorError),

	Success: lipgloss.NewStyle().
		Foreground(colorSuccess),

	Selected: lipgloss.NewStyle().
		Background(colorSelected).
		Foreground(colorFg).
		Bold(true),

	Focused: lipgloss.NewStyle().
		BorderStyle(lipgloss.RoundedBorder()).
		BorderForeground(colorPrimary),

	Unfocused: lipgloss.NewStyle().
		BorderStyle(lipgloss.RoundedBorder()).
		BorderForeground(colorBorder),

	ActiveTab: lipgloss.NewStyle().
		Bold(true).
		Foreground(colorPrimary).
		Padding(0, 1),

	InactiveTab: lipgloss.NewStyle().
		Foreground(colorMuted).
		Padding(0, 1),
}
