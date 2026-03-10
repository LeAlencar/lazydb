package queryeditor

import (
	tea "charm.land/bubbletea/v2"
	"charm.land/bubbles/v2/textarea"
	"charm.land/bubbles/v2/viewport"
)

// Model is the query editor component with a textarea input and results viewport.
type Model struct {
	textarea textarea.Model
	viewport viewport.Model
	results  string
}

// New creates a new query editor model.
func New() Model {
	ta := textarea.New()
	ta.Placeholder = "SELECT * FROM …"
	ta.ShowLineNumbers = true

	vp := viewport.New()

	return Model{
		textarea: ta,
		viewport: vp,
	}
}

// Init implements tea.Model.
func (m Model) Init() tea.Cmd {
	return textarea.Blink
}

// Update implements tea.Model.
func (m Model) Update(msg tea.Msg) (Model, tea.Cmd) {
	var (
		taCmd tea.Cmd
		vpCmd tea.Cmd
	)

	switch msg := msg.(type) {
	case tea.KeyMsg:
		switch msg.String() {
		case "ctrl+enter":
			// TODO: execute query and update viewport with results
			m.results = "Query executed. (not yet implemented)"
			m.viewport.SetContent(m.results)
			return m, nil
		}
	}

	m.textarea, taCmd = m.textarea.Update(msg)
	m.viewport, vpCmd = m.viewport.Update(msg)
	return m, tea.Batch(taCmd, vpCmd)
}

// View implements tea.Model.
func (m Model) View() string {
	return "── Query Editor ─────────────────\n" +
		m.textarea.View() + "\n" +
		"── Results ──────────────────────\n" +
		m.viewport.View()
}
