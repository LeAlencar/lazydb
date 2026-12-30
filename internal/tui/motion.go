package tui

import (
	"context"
	"math"
	"os"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/tui/components/grid"
)

const (
	motionFrames = 4
	motionStep   = 35 * time.Millisecond
	progressStep = 3 * motionStep
)

func staticMotion(a config.Appearance) bool {
	return a.ReducedMotion || os.Getenv("LAZYDB_REDUCE_MOTION") == "1" ||
		os.Getenv("NO_COLOR") != "" || os.Getenv("TERM") == "dumb" || a.Icons != nil && !*a.Icons
}

// Each series owns one cancellable wait. A new pointer identifies every
// delivered frame, even if the user reverses direction before its deadline.
type motionFrame struct {
	ctx     context.Context
	cancel  context.CancelFunc
	started time.Time
	frame   int
}

func newMotion(owner context.Context) motionFrame {
	ctx, cancel := context.WithCancel(owner)
	return motionFrame{ctx: ctx, cancel: cancel, started: time.Now()}
}

func (f motionFrame) stop() {
	if f.cancel != nil {
		f.cancel()
	}
}

func (f motionFrame) wait(step time.Duration, msg tea.Msg) tea.Cmd {
	due := f.started.Add(time.Duration(f.frame+1) * step)
	return func() tea.Msg {
		if f.ctx.Err() != nil {
			return nil
		}
		timer := time.NewTimer(time.Until(due))
		defer timer.Stop()
		select {
		case <-f.ctx.Done():
			return nil
		case <-timer.C:
			return msg
		}
	}
}

// Skip missed frames. A late event cannot start another full animation.
func (f *motionFrame) advance(step time.Duration) bool {
	f.frame = max(f.frame+1, int(time.Since(f.started)/step))
	if f.frame >= motionFrames || f.ctx.Err() != nil {
		f.stop()
		return false
	}
	return true
}

type panelReveal struct {
	motionFrame
	height, width float64
}

func (w *workspace) stopPanel() {
	if w.reveal != nil {
		w.reveal.stop()
		w.reveal = nil
	}
	w.animating = false
}

// Paint the first step synchronously so a newly focused editor accepts and
// shows input immediately. Both pane sizes share the same deadline.
func (m *Model) transition() tea.Cmd {
	h, w := m.queryTarget(), m.explorerTarget()
	if m.reducedMotion || m.height < 21 || m.workspace != m.tabs[m.current] || h == m.queryHeight && w == m.explorerWidth {
		m.snapLayout()
		return nil
	}
	if r := m.reveal; r != nil && r.height == h && r.width == w {
		m.layout()
		return nil
	}
	m.stopPanel()
	m.queryVelocity, m.explorerVelocity = 0, 0
	m.animating = true
	return m.paintPanel(panelReveal{newMotion(m.session), h, w}, 1)
}

func (m *Model) paintPanel(next panelReveal, steps int) tea.Cmd {
	for range steps {
		m.queryHeight, m.queryVelocity = m.spring.Update(m.queryHeight, m.queryVelocity, next.height)
		m.explorerWidth, m.explorerVelocity = m.spring.Update(m.explorerWidth, m.explorerVelocity, next.width)
	}
	m.reveal = &next
	if math.Round(m.queryHeight) == next.height && math.Round(m.explorerWidth) == next.width {
		m.snapLayout()
		return nil
	}
	m.layout()
	return next.wait(motionStep, &next)
}

type recordReveal struct {
	motionFrame
	grid *grid.Model
}

func (m Model) expansionTarget(key string) *grid.Model {
	if key == "enter" && !m.reducedMotion {
		if g := m.activeGrid(); g != nil && !g.Detail() {
			return g
		}
	}
	return nil
}

func (w *workspace) stopExpansion() {
	if r := w.expansion; r != nil {
		r.stop()
		r.grid.SetRecordCue("")
		w.expansion = nil
	}
}

func (m *Model) paintExpansion(next recordReveal) tea.Cmd {
	next.grid.SetRecordCue([...]string{"▁", "▃", "▅", "▇"}[next.frame])
	m.expansion = &next
	return next.wait(motionStep, &next)
}

type progressCue struct{ motionFrame }

func (w *workspace) stopProgress() {
	if w.progress != nil {
		w.progress.stop()
		w.progress = nil
	}
}

// One delayed pulse covers concurrent schema and SQL reads. The running
// label and cancel shortcut are present immediately, including in plain mode.
func (m *Model) beginProgress() tea.Cmd {
	if m.reducedMotion || m.progress != nil || m.workspace != m.tabs[m.current] {
		return nil
	}
	p := &progressCue{newMotion(m.session)}
	p.started = p.started.Add(tableLoadingDelay)
	p.frame = -1
	m.progress = p
	return p.wait(progressStep, p)
}

func (p *progressCue) marker() string {
	if p == nil || p.frame < 0 {
		return "◌"
	}
	return [...]string{"◴", "◷", "◶", "◵"}[p.frame]
}

func (w *workspace) interruptCues() {
	if w.recordMove != nil {
		w.recordMove.stop()
		w.recordMove = nil
	}
	w.stopExpansion()
	w.stopProgress()
}

func (w *workspace) stopMotion() {
	w.stopPanel()
	w.interruptCues()
}

func (m *Model) motionTick(msg tea.Msg) tea.Cmd {
	switch shown := msg.(type) {
	case *panelReveal:
		if shown != nil && shown == m.reveal {
			next := *shown
			if !next.advance(motionStep) {
				m.snapLayout()
				return nil
			}
			return m.paintPanel(next, next.frame-shown.frame)
		}
	case *recordReveal:
		if shown != nil && shown == m.expansion {
			next := *shown
			if next.grid == m.activeGrid() && next.grid.Detail() && next.advance(motionStep) {
				return m.paintExpansion(next)
			}
			m.stopExpansion()
		}
	case *progressCue:
		if shown != nil && shown == m.progress {
			next := *shown
			if m.running&(schemaWork|sqlWork) != 0 && next.advance(progressStep) {
				m.progress = &next
				return next.wait(progressStep, &next)
			}
			m.stopProgress()
		}
	}
	return nil
}
