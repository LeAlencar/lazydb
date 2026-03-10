package tableview

import (
	tea "charm.land/bubbletea/v2"
	"charm.land/bubbles/v2/table"
)

// Model is the main panel component for displaying table data, structure, and indexes.
type Model struct {
	table      table.Model
	activeTab  int
}

const (
	tabData      = 0
	tabStructure = 1
	tabIndexes   = 2
)

// New creates a new tableview model.
func New() Model {
	t := table.New(
		table.WithColumns([]table.Column{}),
		table.WithRows([]table.Row{}),
		table.WithFocused(false),
	)
	return Model{table: t}
}

// Init implements tea.Model.
func (m Model) Init() tea.Cmd {
	return nil
}

// Update implements tea.Model.
func (m Model) Update(msg tea.Msg) (Model, tea.Cmd) {
	var cmd tea.Cmd
	m.table, cmd = m.table.Update(msg)
	return m, cmd
}

// View implements tea.Model.
func (m Model) View() string {
	tabs := []string{"Data", "Structure", "Indexes"}
	header := ""
	for i, t := range tabs {
		if i == m.activeTab {
			header += "[" + t + "] "
		} else {
			header += " " + t + "  "
		}
	}
	return header + "\n" + m.table.View()
}
