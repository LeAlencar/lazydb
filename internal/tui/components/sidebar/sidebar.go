package sidebar

import (
	tea "charm.land/bubbletea/v2"
	"charm.land/bubbles/v2/list"
)

// Model is the sidebar component showing the database/schema/table tree.
type Model struct {
	list list.Model
}

// New creates a new sidebar model.
func New() Model {
	delegate := list.NewDefaultDelegate()
	l := list.New([]list.Item{}, delegate, 0, 0)
	l.Title = "Explorer"
	l.SetShowHelp(false)
	return Model{list: l}
}

// Init implements tea.Model.
func (m Model) Init() tea.Cmd {
	return nil
}

// Update implements tea.Model.
func (m Model) Update(msg tea.Msg) (Model, tea.Cmd) {
	var cmd tea.Cmd
	m.list, cmd = m.list.Update(msg)
	return m, cmd
}

// View implements tea.Model.
func (m Model) View() string {
	return m.list.View()
}
