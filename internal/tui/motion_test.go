package tui

import (
	"fmt"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/render"
)

func motionFixture(m *Model) {
	m.relatedPreview = false
	m.focus(panelMain)
	m.tableview.SetLoading("main", "orders")
	m.tableview.SetData(benchRows(200))
	m.snapLayout()
}

func motionScreen(t *testing.T, m *Model) string {
	t.Helper()
	return strings.Join(layoutRows(t, tea.WindowSizeMsg{Width: m.width, Height: m.height}, m.View().Content), "\n")
}

func TestMotionPanels(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := testApp(t)
		m.reducedMotion = false
		motionFixture(&m)
		open := tea.KeyPressMsg{Code: ':', Text: ":"}
		close := tea.KeyPressMsg{Code: tea.KeyEscape}
		for range 8 {
			cmd := step(&m, open)
			if cmd == nil || m.activePanel != panelQuery || !strings.Contains(motionScreen(t, &m), "SQL") {
				t.Fatal("editor unavailable on first frame")
			}
			old := cmd()
			step(&m, close)
			reverse := m.reveal
			if reverse == nil || m.activePanel != panelSidebar || step(&m, old) != nil || m.reveal != reverse {
				t.Fatal("queued reveal advanced the reversal")
			}
		}
		cmd := step(&m, open)
		typeText(&m, "SELECT '東京'")
		if cmd() != nil || m.reveal != nil || m.queryeditor.SQL() != "SELECT '東京'" || !strings.Contains(motionScreen(t, &m), "東京") {
			t.Fatal("input waited for the reveal")
		}
		cmd = step(&m, close)
		for i := 0; cmd != nil; i++ {
			if i >= motionFrames {
				t.Fatal("panel kept scheduling frames")
			}
			cmd = step(&m, cmd())
			motionScreen(t, &m)
		}
		final := m.View().Content
		m.snapLayout()
		if m.animating || m.queryHeight != 0 || final != m.View().Content {
			t.Fatal("settled layout differs from an instant close")
		}
		late := step(&m, open)()
		m.addWorkspace("second")
		defer m.Close()
		if step(&m, late) != nil || m.showQuery || m.tabs[0].reveal != nil {
			t.Fatal("inactive reveal survived a tab switch")
		}
		m.activate(0)
		if m.queryHeight != m.queryTarget() || m.activePanel != panelQuery {
			t.Fatal("re-entering tab replayed a reveal")
		}
		late = step(&m, close)()
		step(&m, tea.WindowSizeMsg{Width: 32, Height: 12})
		if step(&m, late) != nil || step(&m, open) != nil || m.animating || m.queryHeight != 10 {
			t.Fatal("compact layout did not snap")
		}
		motionScreen(t, &m)
	})
}

func TestMotionRecord(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := testApp(t)
		m.reducedMotion = false
		motionFixture(&m)
		enter := tea.KeyPressMsg{Code: tea.KeyEnter}
		cmd := step(&m, enter)
		start := time.Now()
		for _, mark := range []string{"▁", "▃", "▅", "▇", ""} {
			frame := motionScreen(t, &m)
			_, heading, found := strings.Cut(frame, "Row 1 · #1 id")
			if !found || !strings.Contains(frame, "João") || !m.activeGrid().Detail() {
				t.Fatal(frame)
			}
			right, _, _ := strings.Cut(heading, "\n")
			if strings.TrimSpace(right) != mark {
				t.Fatal("cue moved the record heading", frame)
			}
			t.Logf("%3d ms  Row 1 · #1 id%s", time.Since(start).Milliseconds(), right)
			if mark == "" {
				if cmd != nil || m.expansion != nil || time.Since(start) != motionFrames*motionStep {
					t.Fatal("record animation did not stop")
				}
				break
			}
			cmd = step(&m, cmd())
		}
		step(&m, enter)
		old := step(&m, enter)()
		step(&m, enter)
		cmd = step(&m, enter)
		now := m.expansion
		if step(&m, old) != nil || m.expansion != now {
			t.Fatal("reopening detail accepted an old frame")
		}
		step(&m, tea.KeyPressMsg{Code: tea.KeyRight})
		if cmd() != nil || m.expansion != nil || !strings.Contains(motionScreen(t, &m), "Row 2 · #1 id") {
			t.Fatal("detail blocked navigation")
		}
		step(&m, enter)
		cmd = step(&m, enter)
		step(&m, tea.WindowSizeMsg{Width: 32, Height: 12})
		if cmd() != nil || m.expansion != nil || !strings.Contains(motionScreen(t, &m), "Row 2 · #1 id") {
			t.Fatal("resize lost the current row or kept a pending frame")
		}
	})
}

func TestMotionSQLRecord(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := testApp(t)
		m.reducedMotion = false
		m.showQuery = true
		m.focus(panelQuery)
		m.snapLayout()
		m.queryeditor.AddBatch("SELECT 1", render.NewGrid(benchRows(2)), false)
		step(&m, controlKey('o'))
		cmd := step(&m, tea.KeyPressMsg{Code: tea.KeyEnter})
		if cmd == nil || m.expansion == nil || !strings.Contains(motionScreen(t, &m), "▁") {
			t.Fatal("SQL result did not open immediately")
		}
		late := cmd()
		m.useAppearance(config.Appearance{ReducedMotion: true})
		if step(&m, late) != nil || m.expansion != nil || !m.activeGrid().Detail() || strings.Contains(motionScreen(t, &m), "▁") {
			t.Fatal("switching appearance replayed an old frame or closed the record")
		}
	})
}

func TestMotionProgress(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := testApp(t)
		m.reducedMotion = false
		m.pool = &slowQuery{}
		m.showQuery = true
		m.focus(panelQuery)
		m.snapLayout()
		m.queryeditor.SetQuery("SELECT 1")
		start := time.Now()
		submit := step(&m, tea.KeyPressMsg{Code: tea.KeyF5})
		// Hold back the read and run only its display command.
		cmd := step(&m, submit())().(tea.BatchMsg)[1]
		m.sidebar.StartLoading()
		m.beginWork(schemaWork)
		if m.beginProgress() != nil {
			t.Fatal("overlapping reads scheduled an extra timer")
		}
		for i, mark := range []string{"◌", "◴", "◷", "◶", "◵", "◌"} {
			frame := motionScreen(t, &m)
			if !strings.Contains(frame, mark+" Executing query") || !strings.Contains(frame, mark+" Loading") || !strings.Contains(frame, "ctrl+x cancel") {
				t.Fatal(frame)
			}
			t.Logf("%3d ms  %s Loading…   %s Executing query…   ctrl+x cancel", time.Since(start).Milliseconds(), mark, mark)
			if i == motionFrames+1 {
				if cmd != nil || m.progress != nil || time.Since(start) != tableLoadingDelay+motionFrames*progressStep {
					t.Fatal("pending reads continued rendering")
				}
				break
			}
			cmd = step(&m, cmd())
			if i == 0 && time.Since(start) != tableLoadingDelay {
				t.Fatal("progress did not wait for a slow read")
			}
		}
		step(&m, controlKey('x'))
		if m.hasRunningSQL() || m.running != schemaWork {
			t.Fatal("stopping animation affected query cancellation")
		}
	})
}

func TestMotionStopsWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := testApp(t)
		m.reducedMotion = false
		m.beginWork(schemaWork)
		cmd := m.beginProgress()
		start := time.Now()
		done := make(chan tea.Msg, 1)
		go func() { done <- cmd() }()
		synctest.Wait()
		m.finishWork(schemaWork, false)
		if <-done != nil || m.progress != nil || time.Since(start) != 0 {
			t.Fatal("fast read left an active timer")
		}
		m.beginWork(schemaWork)
		late := bind(m.workspace, m.beginProgress())()
		m.finishWork(schemaWork, false)
		m.beginWork(schemaWork)
		cmd = m.beginProgress()
		current := m.progress
		if step(&m, late) != nil || m.progress != current {
			t.Fatal("obsolete progress advanced another read")
		}
		m.addWorkspace("second")
		defer m.Close()
		if cmd() != nil || current.ctx.Err() == nil || m.tabs[0].progress != nil || m.tabs[0].running != schemaWork {
			t.Fatal("switching tabs left a timer or interrupted the read")
		}
		m.activate(0)
		cmd = m.beginProgress()
		current = m.progress
		m.close()
		if cmd() != nil || m.progress != nil || current.ctx.Err() == nil {
			t.Fatal("workspace close left an active timer")
		}
	})
}

func TestMotionStatic(t *testing.T) {
	for _, tc := range []struct {
		name, term, noColor, reduce string
		appearance                  config.Appearance
	}{
		{"environment", "xterm", "", "1", config.Appearance{}},
		{"preference", "xterm", "", "", config.Appearance{ReducedMotion: true}},
		{"basic", "dumb", "", "", config.Appearance{}},
		{"no color", "xterm", "1", "", config.Appearance{}},
		{"no icons", "xterm", "", "", config.Appearance{Icons: new(false)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("TERM", tc.term)
			t.Setenv("NO_COLOR", tc.noColor)
			t.Setenv("LAZYDB_REDUCE_MOTION", tc.reduce)
			m := NewWithDSN(&config.Config{Appearance: tc.appearance}, "synthetic")
			defer m.Close()
			step(&m, tea.WindowSizeMsg{Width: 80, Height: 24})
			motionFixture(&m)
			if !m.reducedMotion || step(&m, tea.KeyPressMsg{Code: tea.KeyEnter}) != nil || !m.activeGrid().Detail() || m.expansion != nil {
				t.Fatal("static record scheduled a frame")
			}
			step(&m, tea.KeyPressMsg{Code: tea.KeyEnter})
			m.beginWork(schemaWork)
			if step(&m, tea.KeyPressMsg{Code: ':'}) != nil || m.animating || m.queryHeight != m.queryTarget() || m.beginProgress() != nil {
				t.Fatal("static mode scheduled motion")
			}
		})
	}
}

// Render one full terminal frame with the same record open in both cases.
func BenchmarkMotionRecord(b *testing.B) {
	for _, size := range []tea.WindowSizeMsg{{Width: 80, Height: 24}, {Width: 144, Height: 44}} {
		for _, state := range []string{"cue", "settled"} {
			b.Run(fmt.Sprintf("%dx%d/%s", size.Width, size.Height, state), func(b *testing.B) {
				m := NewWithDSN(&config.Config{}, "synthetic")
				defer m.Close()
				m.reducedMotion = state == "settled"
				step(&m, size)
				motionFixture(&m)
				step(&m, tea.KeyPressMsg{Code: tea.KeyEnter})
				if !m.activeGrid().Detail() || (m.expansion != nil) != (state == "cue") {
					b.Fatal("expected record fixture")
				}
				b.ReportAllocs()
				for b.Loop() {
					frameSink = m.View().Content
				}
			})
		}
	}
}
