package cli

import (
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/tui/components/cellview"
	"github.com/lealencar/lazydb/internal/tui/components/grid"
)

type diffView struct {
	grid          grid.Model
	cell          *cellview.Model
	summary       string
	width, height int
}

func newDiffView(table *db.QueryResult, summary string) diffView {
	return diffView{grid: grid.New(table), summary: summary}
}

func (m diffView) Init() tea.Cmd { return nil }

func (m diffView) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if cellInput(&m.cell, &m.grid, msg, m.width, m.height) {
		return m, nil
	}
	if m.grid.FieldInput(msg) {
		return m, nil
	}
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case tea.KeyPressMsg:
		switch key := msg.String(); key {
		case "q", "esc", "ctrl+c":
			return m, tea.Quit
		case "up", "down", "left", "right", "h", "j", "k", "l", "g", "G", "home", "end", "pgup", "pgdown", "enter":
			m.grid.Key(key, m.width, max(1, m.height-2))
		}
	}
	return m, nil
}

func (m diffView) View() tea.View {
	v := tea.View{AltScreen: true}
	if m.width <= 0 || m.height <= 0 {
		return v
	}
	if m.width < 24 || m.height < 5 {
		v.Content = ansi.Truncate("Resize to 24 × 5 or q to quit", m.width, "…")
		return v
	}
	if m.cell != nil {
		v.Content = m.cell.View(m.width, m.height)
		return v
	}
	hint := "q quit · ↑↓←→ move · enter detail · i cell · " + m.grid.Position()
	if m.grid.Detail() {
		hint = m.grid.RecordHint(m.width)
	}
	v.Content = ansi.Truncate(m.summary, m.width, "…") + "\n" +
		m.grid.View(m.width, m.height-2) + "\n" +
		ansi.Truncate(hint, m.width, "…")
	return v
}
