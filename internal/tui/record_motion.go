package tui

import (
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/lealencar/lazydb/internal/theme"
)

const (
	recordFrames = 4
	recordStep   = 35 * time.Millisecond
)

// A move waits for the owning page to restore its cursor. Each displayed
// frame is also the token for its one outstanding tick. Replacing the page
// or interrupting the move invalidates even an already queued tick.
type recordMove struct {
	back    bool
	started time.Time
	frame   int
}

func (m *Model) advanceRecordMove(move *recordMove) tea.Cmd {
	m.recordMove = nil
	if move == nil || m.reducedMotion || m.workspace != m.tabs[m.current] || m.activePanel != panelMain || !m.tableview.DataActive() {
		return nil
	}
	g, _ := m.tableview.Record()
	if len(g.Data.Rows) == 0 {
		return nil
	}
	next := *move
	now := time.Now()
	if next.started.IsZero() {
		next.started = now
	} else {
		// Skip missed frames instead of replaying them on a slow terminal.
		next.frame = max(next.frame+1, int(now.Sub(next.started)/recordStep))
		if next.frame >= recordFrames {
			return nil
		}
	}
	m.recordMove = &next
	due := next.started.Add(time.Duration(next.frame+1) * recordStep)
	return tea.Tick(due.Sub(now), func(time.Time) tea.Msg { return &next })
}

func (move *recordMove) marker() string {
	if move == nil || move.started.IsZero() {
		return ""
	}
	x, arrow := move.frame, theme.Symbol("→", ">")
	if move.back {
		x, arrow = recordFrames-1-x, theme.Symbol("←", "<")
	}
	return strings.Repeat(" ", x) + arrow + strings.Repeat(" ", recordFrames-1-x)
}
