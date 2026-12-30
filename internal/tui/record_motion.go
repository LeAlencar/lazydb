package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/lealencar/lazydb/internal/theme"
)

// A move waits for the owning page to restore its cursor.
type recordMove struct {
	motionFrame
	back bool
}

func (m *Model) advanceRecordMove(move *recordMove) tea.Cmd {
	m.recordMove = nil
	if move == nil {
		return nil
	}
	g, _ := m.tableview.Record()
	if m.reducedMotion || m.workspace != m.tabs[m.current] || m.activePanel != panelMain || !m.tableview.DataActive() || len(g.Data.Rows) == 0 {
		move.stop()
		return nil
	}
	next := *move
	if next.started.IsZero() {
		next.motionFrame = newMotion(m.session)
	} else if !next.advance(motionStep) {
		return nil
	}
	m.recordMove = &next
	return next.wait(motionStep, &next)
}

func (move *recordMove) marker() string {
	if move == nil || move.started.IsZero() {
		return ""
	}
	x, arrow := move.frame, theme.Symbol("→", ">")
	if move.back {
		x, arrow = motionFrames-1-x, theme.Symbol("←", "<")
	}
	return strings.Repeat(" ", x) + arrow + strings.Repeat(" ", motionFrames-1-x)
}
