package statusbar

import (
	"fmt"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/theme"
	"github.com/lealencar/lazydb/internal/tui/components"
)

type Model struct {
	connection, status string
	elapsed, latency   time.Duration
}

func New() Model { return Model{connection: "offline", status: "ready"} }

func (m *Model) SetConnection(database, host string, latency time.Duration) {
	m.connection = database + " @ " + host
	m.latency = latency
}

func (m *Model) SetStatus(s string) {
	m.status = s
	m.elapsed = 0
}

func (m *Model) SetExecDuration(d time.Duration) { m.elapsed = d }

func (m Model) Connection() string { return render.Cell(m.connection) }
func (m Model) Failed() bool {
	return strings.Contains(m.status, "failed") || strings.HasSuffix(m.status, "error")
}

func (m Model) View() string {
	status := render.Cell(m.status)
	if m.Failed() {
		status = lipgloss.NewStyle().Foreground(theme.Active.Error).Render(status)
	}
	if m.elapsed > 0 {
		status += "  " + components.Muted(formatDuration(m.elapsed))
	}
	if m.status == "ready" && m.latency > 0 {
		status += "  " + components.Muted(formatDuration(m.latency))
	}
	return status
}

func formatDuration(d time.Duration) string {
	if d < time.Millisecond {
		return fmt.Sprintf("%dμs", d.Microseconds())
	}
	if d < time.Second {
		return fmt.Sprintf("%dms", d.Milliseconds())
	}
	return fmt.Sprintf("%.2fs", d.Seconds())
}
