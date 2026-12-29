// Package reporteditor edits an isolated copy of unbound report SQL.
// It has no connection, query submission, history or clipboard commands.
package reporteditor

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"charm.land/bubbles/v2/textarea"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"

	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/reporttemplate"
	"github.com/lealencar/lazydb/internal/tui/components"
)

type Model struct {
	draft   reporttemplate.Draft
	names   []string
	name    textinput.Model
	sql     textarea.Model
	crlf    bool
	problem string
	parsed  *reporttemplate.Template
}

func New(draft reporttemplate.Draft, names []string) (*Model, error) {
	if len(draft.SQL) > reporttemplate.MaxBytes {
		return nil, errors.New("report template exceeds 1 MiB")
	}
	m := &Model{draft: draft, names: names, name: textinput.New(), sql: textarea.New()}
	components.StyleFilter(&m.name)
	m.name.Prompt, m.name.Placeholder = "", "report name"
	styles := m.name.Styles()
	styles.Cursor.Blink = false
	m.name.SetStyles(styles)
	m.name.KeyMap.Paste.SetEnabled(false)
	m.name.SetValue(draft.Name)

	m.sql.SetVirtualCursor(false)
	m.sql.Prompt = ""
	m.sql.ShowLineNumbers = false
	m.sql.MaxHeight, m.sql.MaxWidth = 0, 0
	m.sql.KeyMap.Paste.SetEnabled(false)
	m.sql.KeyMap.CopySelection.SetEnabled(false)
	m.crlf = strings.Contains(draft.SQL, "\r\n")
	m.sql.SetValue(strings.ReplaceAll(draft.SQL, "\r\n", "\n"))
	if m.source() != draft.SQL {
		return nil, errors.New("cannot edit exactly. Use UTF-8, spaces instead of tabs, consistent line endings and at most 10,000 lines")
	}
	if draft.Replacing() {
		m.sql.Focus()
	} else {
		m.name.Focus()
	}
	m.validate()
	return m, nil
}

func (m *Model) source() string {
	sql := m.sql.Value()
	if m.crlf {
		return strings.ReplaceAll(sql, "\n", "\r\n")
	}
	return sql
}

func (m *Model) Draft() reporttemplate.Draft { return m.draft }

func (m *Model) SaveFailed(err error) {
	m.problem = err.Error()
}

func (m *Model) reject(text string) {
	m.parsed, m.problem = nil, text
}

func (m *Model) validate() {
	if !m.draft.Replacing() && slices.Contains(m.names, m.draft.Name) {
		m.reject("Report already exists. Use a new name or choose the saved report.")
		return
	}
	parsed, err := m.draft.Validate()
	if err != nil {
		m.reject(err.Error())
		return
	}
	m.parsed, m.problem = parsed, ""
}

func (m *Model) toggleField() {
	if m.name.Focused() {
		m.name.Blur()
		m.sql.Focus()
	} else {
		m.sql.Blur()
		m.name.Focus()
	}
}

func (m *Model) Update(msg tea.Msg, width, height int) {
	var text string
	switch v := msg.(type) {
	case tea.KeyPressMsg:
		key := v.String()
		if key == "tab" || key == "shift+tab" || key == "enter" && m.name.Focused() {
			m.toggleField()
			return
		}
		text = v.Text
	case tea.PasteMsg:
		text = strings.ReplaceAll(v.Content, "\r\n", "\n")
		msg = tea.PasteMsg{Content: text}
	default:
		return
	}

	// Bubbles sanitizes control characters and can truncate multi-line
	// pastes. Reject the whole insertion before it replaces any selection.
	if strings.IndexFunc(text, func(r rune) bool {
		return r == utf8.RuneError || unicode.IsControl(r) && (r != '\n' || m.name.Focused())
	}) >= 0 {
		m.reject("Use plain UTF-8 text without tabs or control codes.")
		return
	}
	if m.name.Focused() {
		if len(text) > 64 {
			m.reject("Name must be 1–64 characters.")
			return
		}
		m.name.SetWidth(width - 12)
		m.name, _ = m.name.Update(msg)
		m.draft.Name = m.name.Value()
	} else {
		if key, ok := msg.(tea.KeyPressMsg); ok && key.String() == "enter" {
			text = "\n"
		}
		if text != "" {
			selected := m.sql.SelectedText()
			added := len(text) - len(selected)
			lines := strings.Count(text, "\n") - strings.Count(selected, "\n")
			if m.crlf {
				added += lines
			}
			if len(m.draft.SQL)+added > reporttemplate.MaxBytes || m.sql.LineCount()+lines > 10000 {
				m.reject("Use at most 1 MiB and 10,000 lines.")
				return
			}
		}
		m.sql.SetWidth(width - 8)
		m.sql.SetHeight(height - 9)
		m.sql, _ = m.sql.Update(msg)
		m.draft.SQL = m.source()
	}
	m.validate()
}

// Review returns only display text. Save takes the unmodified draft.
func (m *Model) Review() []string {
	if m.parsed == nil {
		return nil
	}
	m.problem = ""
	lines := []string{"reports/" + m.draft.Name + ".sql", "Shared by all profiles. No SQL will run.",
		fmt.Sprintf("Required parameters (%d)", len(m.parsed.Parameters))}
	for _, p := range m.parsed.Parameters {
		lines = append(lines, "  "+p.Name+" ("+p.Type+")")
	}
	lines = append(lines, "SQL · plain text")
	for line := range strings.SplitSeq(m.sql.Value(), "\n") {
		lines = append(lines, render.Cell(line))
	}
	return lines
}
