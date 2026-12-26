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
// escape sequences never enter the SQL sent to the server or its history.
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
	target                     string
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
	available := max(1, m.height-4)
	if m.browsing {
		return min(3, max(1, available/4))
	}
	if m.results.Data == nil && m.err == "" && !m.loading {
		return max(1, available-2)
	}
	return min(14, max(1, available*2/5))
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

func (m *Model) SetTarget(target string) { m.target = render.Cell(target) }

func (m *Model) SetQuery(sql string) { m.textarea.SetValue(sql) }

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

func (m *Model) Run() tea.Cmd {
	query := strings.TrimSpace(m.textarea.Value())
	if query == "" || m.loading {
		return nil
	}
	m.loading = true
	m.err = ""
	m.results = grid.Model{}
	if len(m.history) == 0 || m.history[len(m.history)-1] != query {
		m.history = append(m.history, query)
	}
	m.historyIdx, m.draft = -1, ""
	return func() tea.Msg { return ExecuteQueryMsg{Query: query} }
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
			cmd := m.Run()
			return m, cmd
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

func (m Model) cursorLine() int {
	if !m.focused || m.browsing {
		return -1
	}
	return m.textarea.Line()
}

// sqlWindow returns the lines on screen and their offset in the wrapped SQL.
func (m Model) sqlWindow() ([]string, int) {
	h := m.editorHeight()
	src := m.textarea.Value()
	lines, caret := render.SQL(src, max(1, m.width-4), true, m.cursorLine(), m.textarea.Column())
	if src == "" {
		lines[0] += components.Muted("SELECT …")
	}
	start := max(0, min(caret-h/2, len(lines)-h))
	return lines[start:min(start+h, len(lines))], start
}

// Click takes coordinates relative to the panel border. Hit-test against
// the original view before changing modes, since that resizes both panes.
func (m *Model) Click(x, y int) {
	if x < 2 || x >= m.width-2 || y < 1 || y >= m.height-1 {
		return
	}
	h := m.editorHeight()
	if y >= 3+h {
		if m.results.Click(x-2, y-(3+h), m.width-4, m.height-h-4) {
			m.browsing = true
		}
		return
	}
	if y == 2+h { // Results heading
		return
	}
	if y >= 2 {
		m.clickSQL(x-2, y-2)
	}
	m.browsing = false
}

func (m *Model) clickSQL(x, y int) {
	lines, start := m.sqlWindow()
	m.textarea.ClearSelection()
	if y >= len(lines) {
		m.textarea.MoveToEnd()
		return
	}
	line, col := render.SQLPosition(m.textarea.Value(), m.width-4, m.cursorLine(), m.textarea.Column(), x, start+y)
	if line < m.textarea.Line()-line {
		// An unfocused editor shows the top, even for a caret far below it.
		m.textarea.MoveToBegin()
	}
	// Bubbles moves one visual row at a time. Start each step at
	// the edge of the logical line to skip its soft wraps.
	for range m.textarea.Line() - line {
		m.textarea.CursorStart()
		m.textarea.CursorUp()
	}
	for range line - m.textarea.Line() {
		m.textarea.CursorEnd()
		m.textarea.CursorDown()
	}
	m.textarea.SetCursorColumn(col)
}

// Scroll moves the result selection or record viewport without editing SQL.
func (m *Model) Scroll(delta int) {
	if delta == 0 || m.results.Data == nil || len(m.results.Data.Rows) == 0 {
		return
	}
	m.browsing = true
	key := "down"
	if delta < 0 {
		key, delta = "up", -delta
	}
	for range delta {
		m.results.Key(key, m.width-4, m.height-m.editorHeight()-4)
	}
}

func (m Model) View() string {
	w := max(1, m.width-4)
	h := m.editorHeight()
	t := theme.Active
	line, col := m.textarea.Line(), m.textarea.Column()
	header := components.Title("Query Editor")
	if m.target != "" {
		header += "  " + lipgloss.NewStyle().Foreground(t.Secondary).Render(ansi.Truncate(m.target, max(1, w-14), "…"))
	} else {
		header += "  " + components.Muted("SQL")
	}
	header = components.Across(w, header, components.Muted(fmt.Sprintf("Ln %d   Col %d", line+1, col+1)))
	lines, _ := m.sqlWindow()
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
		if m.browsing && m.focused {
			body = m.results.View(w, max(1, m.height-h-4))
		} else {
			body = m.results.UnfocusedView(w, max(1, m.height-h-4))
		}
	default:
		body = components.Muted("F5 or ctrl+enter to run")
	}
	if n := w - ansi.StringWidth(heading) - 2; n > 0 {
		heading += "  " + lipgloss.NewStyle().Foreground(t.Border).Render(strings.Repeat("─", n))
	}
	return components.Panel(m.width, m.height, m.focused, strings.Join([]string{header, editor, heading, body}, "\n"))
}
