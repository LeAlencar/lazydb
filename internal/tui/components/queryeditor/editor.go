package queryeditor

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/textarea"
	"charm.land/bubbles/v2/viewport"
	"charm.land/lipgloss/v2"
	"github.com/lealencar/lazydb/internal/db"
)

// ExecuteQueryMsg is emitted when the user presses ctrl+enter to run a query.
type ExecuteQueryMsg struct {
	Query string
}

// QueryResultMsg is sent back from the root model with query results.
type QueryResultMsg struct {
	Result *db.QueryResult
	Query  string
}

// QueryErrMsg is sent back from the root model when a query fails.
type QueryErrMsg struct {
	Err   error
	Query string
}

// SQL keywords for basic syntax highlighting.
var sqlKeywords = map[string]bool{
	"SELECT": true, "FROM": true, "WHERE": true, "INSERT": true,
	"UPDATE": true, "DELETE": true, "CREATE": true, "DROP": true,
	"ALTER": true, "TABLE": true, "INTO": true, "VALUES": true,
	"SET": true, "AND": true, "OR": true, "NOT": true,
	"NULL": true, "IS": true, "IN": true, "LIKE": true,
	"ORDER": true, "BY": true, "GROUP": true, "HAVING": true,
	"LIMIT": true, "OFFSET": true, "JOIN": true, "LEFT": true,
	"RIGHT": true, "INNER": true, "OUTER": true, "ON": true,
	"AS": true, "DISTINCT": true, "COUNT": true, "SUM": true,
	"AVG": true, "MIN": true, "MAX": true, "CASE": true,
	"WHEN": true, "THEN": true, "ELSE": true, "END": true,
	"BEGIN": true, "COMMIT": true, "ROLLBACK": true, "WITH": true,
	"UNION": true, "ALL": true, "EXISTS": true, "BETWEEN": true,
	"ASC": true, "DESC": true, "TRUE": true, "FALSE": true,
}

// Model is the query editor component with a textarea input and results viewport.
type Model struct {
	textarea textarea.Model
	viewport viewport.Model
	spinner  spinner.Model

	focused bool
	width   int
	height  int

	// Results state
	results   string
	err       string
	loading   bool
	rowCount  int
	lastQuery string

	// Query history
	history    []string
	historyIdx int // -1 means "current input", 0..len-1 means browsing history
	draft      string // stores the current input when browsing history
}

// New creates a new query editor model.
func New() Model {
	ta := textarea.New()
	ta.Placeholder = "SELECT * FROM …"
	ta.ShowLineNumbers = true
	ta.SetHeight(5)

	vp := viewport.New()

	s := spinner.New(spinner.WithSpinner(spinner.Dot))
	s.Style = lipgloss.NewStyle().Foreground(lipgloss.Color("#7C3AED"))

	return Model{
		textarea:   ta,
		viewport:   vp,
		spinner:    s,
		historyIdx: -1,
	}
}

// SetSize updates the dimensions available for rendering.
func (m *Model) SetSize(w, h int) {
	m.width = w
	m.height = h
	innerW := w - 4 // border + padding
	if innerW < 10 {
		innerW = 10
	}
	// Split: textarea gets ~40% of height, viewport gets the rest
	editorH := h * 2 / 5
	if editorH < 3 {
		editorH = 3
	}
	if editorH > 10 {
		editorH = 10
	}
	resultsH := h - editorH - 3 // 3 for headers/dividers
	if resultsH < 2 {
		resultsH = 2
	}

	m.textarea.SetWidth(innerW)
	m.textarea.SetHeight(editorH)
	m.viewport.SetWidth(innerW)
	m.viewport.SetHeight(resultsH)
}

// SetFocused sets whether the query editor has focus.
func (m *Model) SetFocused(focused bool) {
	m.focused = focused
	if focused {
		m.textarea.Focus()
	} else {
		m.textarea.Blur()
	}
}

// Init implements tea.Model.
func (m Model) Init() tea.Cmd {
	return tea.Batch(textarea.Blink, m.spinner.Tick)
}

// Update implements tea.Model.
func (m Model) Update(msg tea.Msg) (Model, tea.Cmd) {
	// Always update spinner when loading
	if m.loading {
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		if cmd != nil {
			return m, cmd
		}
	}

	switch msg := msg.(type) {
	case QueryResultMsg:
		m.loading = false
		m.err = ""
		m.lastQuery = msg.Query
		if msg.Result != nil {
			m.rowCount = len(msg.Result.Rows)
			m.results = formatResultTable(msg.Result, m.width-4)
		} else {
			m.rowCount = 0
			m.results = "Query executed successfully. No rows returned."
		}
		m.viewport.SetContent(m.results)
		m.viewport.SetYOffset(0)
		return m, nil

	case QueryErrMsg:
		m.loading = false
		m.results = ""
		m.rowCount = 0
		m.err = msg.Err.Error()
		m.viewport.SetContent("")
		return m, nil

	case tea.KeyMsg:
		switch msg.String() {
		case "ctrl+enter":
			query := strings.TrimSpace(m.textarea.Value())
			if query == "" {
				return m, nil
			}
			m.loading = true
			m.err = ""
			m.results = ""
			// Add to history (avoid duplicates of last entry)
			if len(m.history) == 0 || m.history[len(m.history)-1] != query {
				m.history = append(m.history, query)
			}
			m.historyIdx = -1
			m.draft = ""
			return m, func() tea.Msg {
				return ExecuteQueryMsg{Query: query}
			}

		case "ctrl+p":
			// Navigate to previous query in history
			if len(m.history) == 0 {
				return m, nil
			}
			if m.historyIdx == -1 {
				// Save current draft and start browsing from the end
				m.draft = m.textarea.Value()
				m.historyIdx = len(m.history) - 1
			} else if m.historyIdx > 0 {
				m.historyIdx--
			}
			m.textarea.SetValue(m.history[m.historyIdx])
			return m, nil

		case "ctrl+n":
			// Navigate to next query in history
			if m.historyIdx == -1 {
				return m, nil
			}
			if m.historyIdx < len(m.history)-1 {
				m.historyIdx++
				m.textarea.SetValue(m.history[m.historyIdx])
			} else {
				// Back to draft
				m.historyIdx = -1
				m.textarea.SetValue(m.draft)
			}
			return m, nil

		case "esc":
			// Let esc bubble up to close the editor (handled by root model)
			return m, nil
		}
	}

	var (
		taCmd tea.Cmd
		vpCmd tea.Cmd
	)
	m.textarea, taCmd = m.textarea.Update(msg)
	m.viewport, vpCmd = m.viewport.Update(msg)
	return m, tea.Batch(taCmd, vpCmd)
}

// View implements tea.Model.
func (m Model) View() string {
	borderColor := lipgloss.Color("#374151")
	if m.focused {
		borderColor = lipgloss.Color("#7C3AED")
	}

	titleStyle := lipgloss.NewStyle().
		Bold(true).
		Foreground(lipgloss.Color("#7C3AED"))

	mutedStyle := lipgloss.NewStyle().
		Foreground(lipgloss.Color("#6B7280"))

	errorStyle := lipgloss.NewStyle().
		Foreground(lipgloss.Color("#EF4444"))

	successStyle := lipgloss.NewStyle().
		Foreground(lipgloss.Color("#10B981"))

	// Header with hints
	header := titleStyle.Render("Query Editor") +
		mutedStyle.Render("  ctrl+enter: run  ctrl+p/n: history  esc: close")

	// Results section
	var resultsContent string
	if m.loading {
		resultsContent = m.spinner.View() + " Executing query..."
	} else if m.err != "" {
		resultsContent = errorStyle.Render("Error: " + m.err)
	} else if m.results != "" {
		status := successStyle.Render(fmt.Sprintf("%d rows returned", m.rowCount))
		resultsContent = status + "\n" + m.viewport.View()
	} else {
		resultsContent = mutedStyle.Render("Results will appear here")
	}

	divider := mutedStyle.Render("── Results ──")

	content := header + "\n" +
		m.textarea.View() + "\n" +
		divider + "\n" +
		resultsContent

	containerStyle := lipgloss.NewStyle().
		BorderStyle(lipgloss.RoundedBorder()).
		BorderForeground(borderColor).
		Padding(0, 1)

	if m.width > 0 {
		containerStyle = containerStyle.Width(m.width - 2)
	}

	return containerStyle.Render(content)
}

// History returns the query history (for testing).
func (m Model) History() []string {
	return m.history
}

// formatResultTable formats a QueryResult as a text table.
func formatResultTable(result *db.QueryResult, maxWidth int) string {
	if result == nil || len(result.Columns) == 0 {
		return "No columns returned."
	}

	numCols := len(result.Columns)

	// Calculate column widths based on content
	widths := make([]int, numCols)
	for i, col := range result.Columns {
		widths[i] = len(col)
	}
	for _, row := range result.Rows {
		for i, cell := range row {
			if i < numCols && len(cell) > widths[i] {
				widths[i] = len(cell)
			}
		}
	}

	// Cap column widths
	maxColW := 40
	if maxWidth > 0 && numCols > 0 {
		perCol := (maxWidth - numCols - 1) / numCols // account for separators
		if perCol < maxColW {
			maxColW = perCol
		}
	}
	if maxColW < 5 {
		maxColW = 5
	}
	for i := range widths {
		if widths[i] > maxColW {
			widths[i] = maxColW
		}
	}

	keywordStyle := lipgloss.NewStyle().
		Bold(true).
		Foreground(lipgloss.Color("#7C3AED"))

	headerStyle := lipgloss.NewStyle().
		Bold(true).
		Foreground(lipgloss.Color("#06B6D4"))

	_ = keywordStyle // reserved for future syntax highlighting

	var b strings.Builder

	// Header row
	for i, col := range result.Columns {
		if i > 0 {
			b.WriteString(" | ")
		}
		b.WriteString(headerStyle.Render(padOrTruncate(col, widths[i])))
	}
	b.WriteString("\n")

	// Separator
	for i, w := range widths {
		if i > 0 {
			b.WriteString("-+-")
		}
		b.WriteString(strings.Repeat("-", w))
	}
	b.WriteString("\n")

	// Data rows
	for _, row := range result.Rows {
		for i := 0; i < numCols; i++ {
			if i > 0 {
				b.WriteString(" | ")
			}
			cell := ""
			if i < len(row) {
				cell = row[i]
			}
			b.WriteString(padOrTruncate(cell, widths[i]))
		}
		b.WriteString("\n")
	}

	return b.String()
}

// padOrTruncate pads or truncates a string to exactly width characters.
func padOrTruncate(s string, width int) string {
	if len(s) > width {
		if width > 3 {
			return s[:width-3] + "..."
		}
		return s[:width]
	}
	return s + strings.Repeat(" ", width-len(s))
}
