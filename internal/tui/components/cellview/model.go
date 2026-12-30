package cellview

import (
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/rivo/uniseg"

	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/theme"
	"github.com/lealencar/lazydb/internal/tui/components"
)

type Model struct {
	Partial                    bool // SQL rows are still arriving
	source                     *db.QueryResult
	field, mode, kind, warning string
	text, pretty               string
	size                       int
	cut                        bool

	// Byte offsets into the active display string survive rewrapping.
	width, anchor int
	lines         []int
	finding       bool
	draft, term   string
	matches       []int
	match         int
}

func (m *Model) Current(data *db.QueryResult) bool { return m.source == data }

func (m *Model) content() string {
	if m.mode == m.kind {
		return m.pretty
	}
	return m.text
}

func (m *Model) wrap(width int) {
	if width == m.width && len(m.lines) > 0 {
		return
	}
	m.width = width
	m.lines = append(m.lines[:0], 0)
	used := 0
	for g := uniseg.NewGraphemes(m.content()); g.Next(); {
		from, to := g.Positions()
		if g.Str() == "\n" {
			m.lines = append(m.lines, to)
			used = 0
			continue
		}
		if used > 0 && used+g.Width() > width {
			m.lines = append(m.lines, from)
			used = 0
		}
		used += g.Width()
	}
}

func (m *Model) top(height int) int {
	i := sort.SearchInts(m.lines, m.anchor+1) - 1
	return min(i, max(0, len(m.lines)-height))
}

// Input consumes only viewer events and reports when to return to the grid.
// No commands, clipboard access or background work originate in this pane.
func (m *Model) Input(msg tea.Msg, w, h int) bool {
	k, ok := msg.(tea.KeyPressMsg)
	if m.finding {
		switch v := msg.(type) {
		case tea.KeyPressMsg:
			switch v.String() {
			case "esc":
				m.finding = false
			case "enter":
				m.finding = false
				m.find(m.draft)
			case "ctrl+u":
				m.draft = ""
			case "backspace":
				last := 0
				for g := uniseg.NewGraphemes(m.draft); g.Next(); {
					last, _ = g.Positions()
				}
				m.draft = m.draft[:last]
			default:
				text := v.Text
				if text == "" && utf8.RuneCountInString(v.String()) == 1 {
					text = v.String()
				}
				m.appendSearch(text)
			}
		case tea.PasteMsg:
			m.appendSearch(v.Content)
		}
		return false
	}
	if !ok {
		return false
	}
	key := k.String()
	height := max(1, h-4)
	m.wrap(max(2, w-2))
	line := m.top(height)
	switch key {
	case "esc", "q":
		return true
	case "/":
		m.finding, m.draft = true, ""
		return false
	case "n", "N":
		if n := len(m.matches); n > 0 {
			delta := 1
			if key == "N" {
				delta = -1
			}
			m.match = (m.match + delta + n) % n
			m.anchor = m.matches[m.match]
		}
		return false
	case "t":
		if m.pretty != "" {
			if m.mode == m.kind {
				m.mode = "Text"
			} else {
				m.mode = m.kind
			}
			m.lines, m.anchor = nil, 0
			m.find(m.term)
		}
		return false
	case "up", "k":
		line--
	case "down", "j":
		line++
	case "pgdown":
		line += height
	case "pgup":
		line -= height
	case "g", "home":
		line = 0
	case "G", "end":
		line = len(m.lines) - 1
	default:
		return false
	}
	m.anchor = m.lines[max(0, min(line, len(m.lines)-height))]
	return false
}

func (m *Model) appendSearch(s string) {
	const limit = 128
	left := limit - len(m.draft)
	m.draft += prefix(escaped(prefix(s, left)), left)
}

// Literal, non-overlapping matches in displayed text, independent of wraps.
func (m *Model) find(term string) {
	m.term, m.matches, m.match = term, nil, 0
	if term == "" {
		return
	}
	s := m.content()
	for offset := 0; offset < len(s); {
		i := strings.Index(s[offset:], term)
		if i < 0 {
			break
		}
		offset += i
		m.matches = append(m.matches, offset)
		offset += len(term)
	}
	if len(m.matches) > 0 {
		m.anchor = m.matches[0]
	}
}

func (m *Model) row(i int) string {
	s := m.content()
	start, end := m.lines[i], len(s)
	if i+1 < len(m.lines) {
		end = m.lines[i+1]
	}
	line := strings.TrimSuffix(s[start:end], "\n")
	if len(m.matches) > 0 {
		at := m.matches[m.match]
		lo, hi := max(0, at-start), min(len(line), at+len(m.term)-start)
		if lo < hi {
			mark := lipgloss.NewStyle().Underline(true).Background(theme.Active.Selected).Render(line[lo:hi])
			return components.Title("> ") + line[:lo] + mark + line[hi:]
		}
	}
	return "  " + line
}

func (m *Model) View(w, h int) string {
	if w < 4 || h < 5 {
		return ""
	}
	m.wrap(w - 2)
	height := h - 4
	top := m.top(height)
	rows := make([]string, 0, min(height, len(m.lines)))
	for i := top; i < min(top+height, len(m.lines)); i++ {
		rows = append(rows, m.row(i))
	}

	title := "Cell · " + m.mode
	if m.Partial {
		title += " · partial"
	} else if m.source.Truncated {
		title += " · rows truncated"
		if ansi.StringWidth(title) > w-2 {
			title = "rows truncated · " + m.mode
		}
	}
	size := "No value"
	if m.size >= 0 {
		size = fmt.Sprintf("%d bytes", m.size)
	} else if m.mode == "Hex" {
		size = "Size unknown"
	}
	if m.cut {
		size = fmt.Sprintf("truncated · %d B", m.size)
	}
	if m.warning != "" {
		size = fmt.Sprintf("%d B · %s", m.size, m.warning)
	}
	if m.Partial {
		size = components.Across(w-2, size, "ctrl+x cancel")
	}
	position := fmt.Sprintf("%d/%d", top+1, len(m.lines))
	status := m.field
	hint := "j/k scroll  / find  n/N matches  g/G ends  esc back"
	if m.pretty != "" {
		next := "text"
		if m.mode == "Text" {
			next = m.kind
		}
		hint = "t " + next + "  " + hint
	}
	if ansi.StringWidth(hint) > w-2 {
		hint = "j/k /find n/N esc back"
		if m.pretty != "" {
			hint = "t swap " + hint
			if w < 31 {
				hint = "t swap /find esc back"
			}
		}
	}
	if m.finding {
		status = "/ " + ansi.TruncateLeft(m.draft, max(0, ansi.StringWidth(m.draft)-w+6), "…") + "_"
		hint = "enter find  esc cancel"
	} else if m.term != "" {
		hits := "No matches"
		if len(m.matches) > 0 {
			hits = fmt.Sprintf("%d/%d", m.match+1, len(m.matches))
		}
		status = hits + "  / " + m.term
	}
	return strings.Join([]string{
		components.Bar(w, components.Title(title), position),
		components.Surface(w, 1, theme.Active.Bg, " "+size),
		components.Surface(w, height, theme.Active.Bg, strings.Join(rows, "\n")),
		components.Bar(w, status, ""),
		components.Surface(w, 1, theme.Active.Bg, " "+components.Muted(hint)),
	}, "\n")
}
