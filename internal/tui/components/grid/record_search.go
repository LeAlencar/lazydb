package grid

import (
	"slices"
	"strings"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/rivo/uniseg"
)

func (m Model) FindingField() bool { return m.record.finding }

// FieldInput keeps lookup local to the open record. While typing, consume
// shortcuts and mouse input before the host can change panels or quit.
func (m *Model) FieldInput(msg tea.Msg) bool {
	if !m.Detail() {
		return false
	}
	switch v := msg.(type) {
	case tea.KeyPressMsg:
		key := v.String()
		if !m.FindingField() {
			switch key {
			case "/", "n", "N":
				m.recordKey(key, 0, 0)
				return true
			}
			return false
		}
		if key == "ctrl+c" || key == "ctrl+x" {
			return false
		}
		m.editFieldSearch(key, v.Text)
		return true
	case tea.PasteMsg:
		if m.FindingField() {
			m.editFieldSearch("", v.Content)
			return true
		}
	case tea.KeyReleaseMsg:
		return true
	case tea.MouseMsg:
		return m.FindingField()
	}
	return false
}

func (m *Model) editFieldSearch(key, text string) {
	r := &m.record
	switch key {
	case "enter":
		r.matches = fieldMatches(m.Data.Columns, r.draft)
		if len(r.matches) > 0 {
			m.SetCursor(m.row, r.matches[0])
		}
		fallthrough
	case "esc":
		r.finding, r.draft = false, ""
	case "ctrl+u":
		r.draft = ""
	case "backspace":
		last := 0
		for g := uniseg.NewGraphemes(r.draft); g.Next(); {
			last, _ = g.Positions()
		}
		r.draft = r.draft[:last]
	default:
		if text == "" && utf8.RuneCountInString(key) == 1 {
			text = key
		}
		r.draft += render.Cell(text)
	}
}

// nil means no search. An empty result keeps the selection and shows a miss.
func fieldMatches(columns []string, term string) []int {
	if term == "" {
		return nil
	}
	needle := strings.ToLower(term)
	matches := []int{}
	for i, name := range columns {
		if strings.Contains(strings.ToLower(render.Cell(name)), needle) {
			matches = append(matches, i)
		}
	}
	return matches
}

func (m *Model) nextField(back bool) {
	hits := m.record.matches
	if len(hits) == 0 {
		return
	}
	i, hit := slices.BinarySearch(hits, m.col)
	if back {
		i--
	} else if hit {
		i++
	}
	m.SetCursor(m.row, hits[(i+len(hits))%len(hits)])
}

func (m Model) RecordHint(w int) string {
	hint := "←→ row  ↑↓ scroll  / field  enter grid"
	switch {
	case m.FindingField():
		hint = "enter find  esc cancel"
	case len(m.record.matches) > 1 && w < 50:
		hint = "←→ row ↑↓line n/N hits"
	case w < 28:
		hint = "←→row ↑↓line /find ↵"
	case w < ansi.StringWidth(hint):
		hint = "←→ row ↑↓ scroll / field ↵"
	case len(m.record.matches) > 0 && w >= 50:
		hint += "  n/N hits"
	}
	return ansi.Truncate(hint, max(1, w), "…")
}
