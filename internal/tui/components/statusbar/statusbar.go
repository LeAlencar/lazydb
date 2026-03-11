package statusbar

import (
	"fmt"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/tui/theme"
)

// Model is the status bar displayed at the bottom of the screen.
type Model struct {
	cfg           *config.Config
	status        string
	execDuration  time.Duration
	showExecTime  bool
	connLatency   time.Duration
	showLatency   bool
}

// New creates a new status bar model.
func New(cfg *config.Config) Model {
	return Model{cfg: cfg, status: "ready"}
}

// SetStatus updates the status message.
func (m *Model) SetStatus(s string) {
	m.status = s
}

// SetExecDuration sets the query execution time to display.
func (m *Model) SetExecDuration(d time.Duration) {
	m.execDuration = d
	m.showExecTime = true
}

// ClearExecDuration hides the execution time.
func (m *Model) ClearExecDuration() {
	m.showExecTime = false
}

// SetConnLatency sets the connection latency to display.
func (m *Model) SetConnLatency(d time.Duration) {
	m.connLatency = d
	m.showLatency = true
}

// View renders the status bar to fit the given width.
func (m Model) View(width int) string {
	t := theme.Active

	style := lipgloss.NewStyle().
		Background(t.Bg).
		Foreground(t.Muted).
		Width(width).
		Padding(0, 1)

	conn := "not connected"
	if c := m.cfg.ActiveConnection(); c != nil {
		conn = fmt.Sprintf("%s @ %s", c.Database, c.Host)
	}

	bar := fmt.Sprintf("lazydb  │  %s  │  %s", conn, m.status)

	if m.showExecTime {
		dur := formatDuration(m.execDuration)
		bar += fmt.Sprintf("  │  %s", dur)
	}

	if m.showLatency {
		lat := formatDuration(m.connLatency)
		bar += fmt.Sprintf("  │  latency: %s", lat)
	}

	return style.Render(bar)
}

// formatDuration formats a duration in a human-friendly way.
func formatDuration(d time.Duration) string {
	if d < time.Millisecond {
		return fmt.Sprintf("%dμs", d.Microseconds())
	}
	if d < time.Second {
		return fmt.Sprintf("%dms", d.Milliseconds())
	}
	return fmt.Sprintf("%.2fs", d.Seconds())
}
