package queryeditor

import (
	"errors"
	"fmt"
	"strings"

	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/theme"
	"github.com/lealencar/lazydb/internal/tui/components"
	"github.com/lealencar/lazydb/internal/tui/components/grid"
)

type ExecuteQueryMsg struct{ Query string }
type QueryResultMsg struct {
	Result *db.QueryResult
	Query  string
}
type QueryErrMsg struct {
	Err   error
	Query string
}

// Model uses the textarea for editing and renders SQL independently. Highlight
// escape sequences never enter the SQL sent to PostgreSQL or its history.
type Model struct {
	textarea                   textarea.Model
	spinner                    spinner.Model
	focused, loading, browsing bool
	width, height              int
	results                    grid.Model
	err                        string
	history                    []string
	historyIdx                 int
	draft                      string
}

func New() Model {
	ta := textarea.New()
	ta.SetVirtualCursor(false)
	ta.Prompt = ""
	ta.MaxHeight = 0
	ta.MaxWidth = 0
	return Model{textarea: ta, spinner: spinner.New(spinner.WithSpinner(spinner.Dot)), historyIdx: -1}
}

func (m Model) editorHeight() int {
	return min(14, max(1, (m.height-4)*2/5))
}

func (m *Model) SetSize(w, h int) {
	m.width, m.height = w, h
	m.textarea.SetWidth(max(8, w-4))
	m.textarea.SetHeight(m.editorHeight())
}

func (m *Model) SetFocused(focused bool) {
	m.focused = focused
	if focused {
		m.textarea.Focus()
	} else {
		m.textarea.Blur()
	}
}

func (m Model) Browsing() bool { return m.browsing }
func (m Model) Init() tea.Cmd  { return m.spinner.Tick }

func queryError(msg QueryErrMsg) string {
	var pg *pgconn.PgError
	if !errors.As(msg.Err, &pg) {
		return render.Cell(msg.Err.Error())
	}
	title := pg.Code
	if pg.Position > 0 {
		runes := []rune(msg.Query)
		before := runes[:min(len(runes), int(pg.Position)-1)]
		line, col := 1, 1
		for _, r := range before {
			if r == '\n' {
				line++
				col = 1
			} else {
				col++
			}
		}
		title += fmt.Sprintf(" · line %d, column %d", line, col)
	}
	s := title + " · " + render.Cell(pg.Message)
	if pg.Hint != "" {
		s += "\nHint: " + render.Cell(pg.Hint)
	}
	return s
}

func (m Model) Update(msg tea.Msg) (Model, tea.Cmd) {
	switch msg := msg.(type) {
	case spinner.TickMsg:
		if !m.loading {
			return m, nil
		}
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		return m, cmd
	case QueryResultMsg:
		m.loading, m.browsing = false, false
		m.err = ""
		m.results = grid.New(msg.Result)
		return m, nil
	case QueryErrMsg:
		m.loading, m.browsing = false, false
		m.err = queryError(msg)
		m.results = grid.Model{}
		return m, nil
	case tea.KeyPressMsg:
		key := msg.String()
		if key == "ctrl+o" && m.results.Data != nil && len(m.results.Data.Rows) > 0 {
			m.browsing = !m.browsing
			return m, nil
		}
		if m.browsing {
			if key == "esc" {
				m.browsing = false
				return m, nil
			}
			cmd := m.results.Key(key, m.width-4, m.height-m.editorHeight()-4)
			return m, cmd
		}
		switch key {
		case "ctrl+enter", "f5":
			query := strings.TrimSpace(m.textarea.Value())
			if query == "" || m.loading {
				return m, nil
			}
			m.loading = true
			m.err = ""
			m.results = grid.Model{}
			if len(m.history) == 0 || m.history[len(m.history)-1] != query {
				m.history = append(m.history, query)
			}
			m.historyIdx, m.draft = -1, ""
			return m, func() tea.Msg { return ExecuteQueryMsg{Query: query} }
		case "ctrl+r":
			m.textarea.Reset()
			m.historyIdx, m.draft = -1, ""
			return m, nil
		case "ctrl+p":
			if len(m.history) == 0 {
				return m, nil
			}
			if m.historyIdx == -1 {
				m.draft = m.textarea.Value()
				m.historyIdx = len(m.history) - 1
			} else if m.historyIdx > 0 {
				m.historyIdx--
			}
			m.textarea.SetValue(m.history[m.historyIdx])
			return m, nil
		case "ctrl+n":
			if m.historyIdx == -1 {
				return m, nil
			}
			if m.historyIdx < len(m.history)-1 {
				m.historyIdx++
				m.textarea.SetValue(m.history[m.historyIdx])
			} else {
				m.historyIdx = -1
				m.textarea.SetValue(m.draft)
			}
			return m, nil
		}
	}
	if m.browsing {
		return m, nil
	}
	var cmd tea.Cmd
	m.textarea, cmd = m.textarea.Update(msg)
	return m, cmd
}

func (m Model) View() string {
	w := max(1, m.width-4)
	h := m.editorHeight()
	t := theme.Active
	line, col := m.textarea.Line(), m.textarea.Column()
	header := components.Title("Query Editor") + "  " + components.Muted(fmt.Sprintf("SQL  ·  %d:%d", line+1, col+1))
	if !m.focused || m.browsing {
		line = -1
	}
	lines, caret := render.SQL(m.textarea.Value(), w, true, line, col)
	if m.textarea.Value() == "" {
		lines[0] += components.Muted("SELECT …")
	}
	start := max(0, min(caret-h/2, len(lines)-h))
	lines = lines[start:min(start+h, len(lines))]
	editor := strings.Join(lines, "\n") + strings.Repeat("\n", h-len(lines))
	heading := components.Title("Results")
	var body string
	switch {
	case m.loading:
		body = m.spinner.View() + " Executing query…"
	case m.err != "":
		body = lipgloss.NewStyle().Foreground(t.Error).Render(ansi.Hardwrap(m.err, w, true))
	case m.results.Data != nil:
		result := m.results.Data
		heading += "  " + lipgloss.NewStyle().Foreground(t.Success).Render(result.Summary())
		if m.browsing {
			heading += "  " + components.Muted(m.results.Position())
		} else if len(result.Rows) > 0 {
			heading += "  " + components.Muted("ctrl+o browse")
		}
		body = m.results.View(w, max(1, m.height-h-4))
	default:
		body = components.Muted("F5 or ctrl+enter to run")
	}
	return components.Panel(m.width, m.height, m.focused, strings.Join([]string{header, editor, heading, body}, "\n"))
}
