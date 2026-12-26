package queryeditor

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/lealencar/lazydb/internal/completion"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/theme"
	"github.com/lealencar/lazydb/internal/tui/components"
)

type CompletionMsg struct {
	Owner   context.Context
	Matches completion.Matches
}

type completionMenu struct {
	owner   context.Context
	cancel  context.CancelFunc
	source  string
	matches completion.Matches
	index   int
	pending bool
}

func (m Model) Completing() bool { return m.menu != nil }

// BeginCompletion snapshots the draft and logical rune position for use by
// the asynchronous metadata request. Never access the textarea from a goroutine.
func (m *Model) BeginCompletion(parent context.Context) (context.Context, string, int) {
	m.dismiss()
	m.browsing = false
	owner, cancel := context.WithCancel(parent)
	sql := m.SQL()
	m.menu = &completionMenu{owner: owner, cancel: cancel, source: sql, pending: true}
	caret := m.textarea.Column()
	for i, line := range strings.SplitN(sql, "\n", m.textarea.Line()+1) {
		if i == m.textarea.Line() {
			break
		}
		caret += utf8.RuneCountInString(line) + 1
	}
	return owner, sql, caret
}

func (m *Model) dismiss() {
	if m.menu != nil {
		m.menu.cancel()
		m.menu = nil
	}
}

func (m *Model) accept() {
	menu := m.menu
	if len(menu.matches.Items) == 0 || menu.owner.Err() != nil || menu.source != m.SQL() {
		m.dismiss()
		return
	}
	replace := menu.matches
	value := []rune(menu.source)
	insert := replace.Items[menu.index].SQL
	head := string(value[:replace.Start]) + insert
	line := strings.Count(head, "\n")
	col := utf8.RuneCountInString(head[strings.LastIndexByte(head, '\n')+1:])
	m.SetQuery(head + string(value[replace.End:]))
	m.setCursor(line, col)
}

func (m Model) suggestionHeight() int { return max(1, m.height-m.editorHeight()-2) }

func (m Model) firstSuggestion() int {
	h := m.suggestionHeight()
	return max(0, min(m.menu.index-h/2, len(m.menu.matches.Items)-h))
}

func (m *Model) moveSuggestion(delta int) {
	m.menu.index = max(0, min(len(m.menu.matches.Items)-1, m.menu.index+delta))
}

// Completion owns execution keys while visible. Typing dismisses the menu and
// lets the same key reach the editor.
func (m *Model) completionKey(key string) bool {
	switch key {
	case "esc", "ctrl+enter", "f5":
		m.dismiss()
	case "tab", "enter":
		m.accept()
	case "up", "shift+tab":
		m.moveSuggestion(-1)
	case "down":
		m.moveSuggestion(1)
	case "pgup":
		m.moveSuggestion(-m.suggestionHeight())
	case "pgdown":
		m.moveSuggestion(m.suggestionHeight())
	default:
		m.dismiss()
		return false
	}
	return true
}

func (m Model) suggestionView() (string, string, string) {
	label := components.Title("Complete")
	if m.menu.pending {
		return label, "esc cancel", components.Muted("  Reading catalog…")
	}
	items := m.menu.matches.Items
	if len(items) == 0 {
		message := "  No suggestions"
		if m.menu.matches.Partial {
			message = "  Catalog unavailable"
		}
		return label, "esc close", components.Muted(message)
	}
	label += components.Muted(fmt.Sprintf("  %d/%d", m.menu.index+1, len(items)))
	hint := "↑↓ choose  enter insert  esc cancel"
	if m.width < 58 {
		hint = "enter insert"
	}
	var rows []string
	start := m.firstSuggestion()
	for i := start; i < min(len(items), start+m.suggestionHeight()); i++ {
		item := items[i]
		left := "  " + render.Cell(item.SQL)
		if i == m.menu.index {
			left = components.Title(theme.Symbol("› ", "> ") + render.Cell(item.SQL))
		}
		row := components.Across(max(1, m.width-1), left, components.Muted(render.Cell(item.Detail)))
		if i == m.menu.index {
			row = theme.Fill(row, theme.Active.Selected)
		}
		rows = append(rows, row)
	}
	return label, hint, strings.Join(rows, "\n")
}
