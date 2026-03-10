package statusbar

import (
	"fmt"

	"charm.land/lipgloss/v2"
	"github.com/lealencar/lazydb/internal/config"
)

// Model is the status bar displayed at the bottom of the screen.
type Model struct {
	cfg    *config.Config
	status string
}

// New creates a new status bar model.
func New(cfg *config.Config) Model {
	return Model{cfg: cfg, status: "ready"}
}

// SetStatus updates the status message.
func (m *Model) SetStatus(s string) {
	m.status = s
}

// View renders the status bar to fit the given width.
func (m Model) View(width int) string {
	style := lipgloss.NewStyle().
		Background(lipgloss.Color("#1F2937")).
		Foreground(lipgloss.Color("#6B7280")).
		Width(width).
		Padding(0, 1)

	conn := "not connected"
	if c := m.cfg.ActiveConnection(); c != nil {
		conn = fmt.Sprintf("%s @ %s", c.Database, c.Host)
	}

	return style.Render(fmt.Sprintf("lazydb  │  %s  │  %s", conn, m.status))
}
