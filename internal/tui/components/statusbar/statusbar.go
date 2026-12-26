package statusbar

import (
	"fmt"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/theme"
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

func (m Model) View(width int) string {
	t := theme.Active
	style := lipgloss.NewStyle().Background(t.Bg).Foreground(t.Fg).Width(width).Padding(0, 1)
	left := "lazydb  │  " + render.Cell(m.connection)
	left = ansi.Truncate(left, max(1, width/2), "…")
	bar := left + "  │  " + render.Cell(m.status)
	if m.elapsed > 0 {
		bar += "  ·  " + formatDuration(m.elapsed)
	}
	latency := "  │  connect " + formatDuration(m.latency)
	if m.latency > 0 && ansi.StringWidth(bar+latency) <= width-2 {
		bar += latency
	}
	return style.Render(ansi.Truncate(bar, max(1, width-2), "…"))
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
