package tui

import (
	"math"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/lealencar/lazydb/internal/theme"
	"github.com/lealencar/lazydb/internal/tui/components"
)

// The workspace's selected buffer remains the only input and command target.
// Keep just the other buffer here, even when the terminal temporarily hides it.
type sqlSplit struct {
	other       *sqlBuffer
	activeRight bool
	collapsed   bool
	fraction    float64
}

func (w *workspace) sqlPanes() (left, right *sqlBuffer) {
	if w.split.activeRight {
		return w.split.other, w.sqlBuffer
	}
	return w.sqlBuffer, w.split.other
}

func (m *Model) toggleSQLSplit() tea.Cmd {
	if m.split.other != nil {
		m.queryeditor.SetFocusMode(false)
		m.split.collapsed = !m.split.collapsed
		return m.move("j")
	}
	if len(m.buffers) == 1 {
		return m.splitWith(m.addBuffer(""))
	}
	m.listBuffers(true)
	return nil
}

func (m *Model) splitWith(b *sqlBuffer) tea.Cmd {
	m.split = sqlSplit{other: m.sqlBuffer, activeRight: true, fraction: m.splitFraction()}
	return m.selectBuffer(b)
}

// Closing a pane leaves its buffer (and any running request) in the switcher.
// Closing the selected buffer also lands here, after the usual discard checks.
func (m *Model) closeSQLPane() tea.Cmd {
	other := m.split.other
	m.split = sqlSplit{}
	return m.selectBuffer(other)
}

const minSQLPane = 32

// The divider's offset within the SQL area also gives the width of the
// left pane. Zero means only the selected buffer is visible.
func (m Model) sqlDivider() int {
	space := m.width - m.leftWidth() - 1
	if m.split.other == nil || m.split.collapsed || m.queryeditor.FocusMode() || space < 2*minSQLPane {
		return 0
	}
	return min(space-minSQLPane, max(minSQLPane, int(math.Round(float64(space)*m.split.fraction))))
}

func (m *Model) resizeSQLSplit(x int) {
	current := m.sqlDivider()
	if current == 0 {
		return
	}
	space := m.width - m.leftWidth() - 1
	x = min(space-minSQLPane, max(minSQLPane, x))
	if x == current {
		return // A clamped keypress must not overwrite the preferred ratio.
	}
	m.split.fraction = float64(x) / float64(space)
	m.layout()
}

func (m Model) activeGridWidth() int {
	if m.activePanel == panelQuery {
		return m.queryeditor.ResultWidth()
	}
	return m.width - m.leftWidth() - 1
}

func (m *Model) layoutSQL(w, h int) {
	m.queryeditor.SetResultLayout(m.panes.Beside, m.panes.EditorPercent)
	if x := m.sqlDivider(); x > 0 {
		m.split.other.queryeditor.SetResultLayout(m.panes.Beside, m.panes.EditorPercent)
		left, right := m.sqlPanes()
		left.queryeditor.SetPaneSize(x, h, "L")
		right.queryeditor.SetPaneSize(w-x-1, h, "R")
		return
	}
	side := ""
	if m.split.other != nil {
		side = "L"
		if m.split.activeRight {
			side = "R"
		}
	}
	m.queryeditor.SetPaneSize(w, h, side)
}

func (m Model) sqlView(top, height int) string {
	view := func(b *sqlBuffer) string {
		hint := ""
		if b.review != "" {
			hint = "Focus pane to review SQL"
		} else if b.demoResults && !b.queryeditor.Running() && m.demoCities != nil && top > 0 {
			if b == m.sqlBuffer && b.queryeditor.Browsing() && m.activePanel == panelQuery {
				hint = "f filter orders"
			} else if m.mouseEnabled && m.split.other == nil {
				hint = "click city to filter"
			}
		}
		return b.queryeditor.ViewBuffer(b.label(), hint, m.progress.marker())
	}
	if m.sqlDivider() == 0 {
		return view(m.sqlBuffer)
	}
	left, right := m.sqlPanes()
	line := components.Muted(theme.Symbol("│", "|"))
	grip := components.Title(theme.Symbol("↔", "+"))
	divider := grip + strings.Repeat("\n"+line, height-1)
	return lipgloss.JoinHorizontal(lipgloss.Top, view(left), divider, view(right))
}

// Tab follows the visual order Explorer, table, left SQL, right SQL. Keep
// normal panel traversal if only the selected buffer fits.
func (m *Model) cyclePanel(back bool) tea.Cmd {
	if m.queryeditor.FocusMode() {
		m.toggleSQLFocus()
	}
	count, direction := panel(2), panel(1)
	if m.showQuery {
		count++
	}
	if back {
		direction = -1
	}
	next := (m.activePanel + count + direction) % count
	if m.sqlDivider() > 0 {
		within := m.activePanel == panelQuery && m.split.activeRight == back
		enter := next == panelQuery && m.split.activeRight != back
		if within || enter {
			return m.selectBuffer(m.split.other)
		}
	}
	m.focus(next)
	return m.transition()
}

// Temporarily override geometry, leaving the tab's expansion, split ratio,
// pane order and preferred sizes untouched. No query or animation is needed.
func (m *Model) toggleSQLFocus() {
	m.queryeditor.SetFocusMode(!m.queryeditor.FocusMode())
	m.snapLayout()
}

func (m Model) bufferShortcuts() []bufferShortcut {
	if m.split.other == nil {
		return append(bufferActions, bufferShortcut{"v", "Split SQL buffers", "buffer-split"})
	}
	toggle := "Collapse SQL split"
	if m.split.collapsed {
		toggle = "Restore SQL split"
	}
	shortcuts := append(bufferActions,
		bufferShortcut{"v", toggle, "buffer-split"},
		bufferShortcut{"tab", "Switch SQL pane", "buffer-other"},
		bufferShortcut{"q", "Close SQL pane", "buffer-unpin"},
	)
	if m.sqlDivider() > 0 {
		shortcuts = append(shortcuts,
			bufferShortcut{"<", "Move SQL divider left", "buffer-left"},
			bufferShortcut{">", "Move SQL divider right", "buffer-right"},
		)
	}
	return shortcuts
}
