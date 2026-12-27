package jsonview

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/theme"
	"github.com/lealencar/lazydb/internal/tui/components"
)

// The original string tokens already escape JSON control characters. Also
// neutralize literal C1 controls, line separators and bidi overrides on screen.
func display(s string, width int) string {
	// A single cell can contain thousands of zero-width combining marks.
	// Bound the bytes sent to the terminal, keeping both ends for long paths.
	if limit := max(128, width*16); len(s) > 2*limit {
		left, right := limit, len(s)-limit
		for !utf8.RuneStart(s[left]) {
			left--
		}
		for !utf8.RuneStart(s[right]) {
			right++
		}
		s = s[:left] + "…" + s[right:]
	}
	return strings.Map(func(r rune) rune {
		if r == '\u2028' || r == '\u2029' || unicode.Is(unicode.Bidi_Control, r) {
			return '�'
		}
		return r
	}, render.Cell(s))
}

func (n *node) kind() string {
	switch n.raw[0] {
	case '{':
		return "object"
	case '[':
		return "array"
	case '"':
		return "string"
	case 't', 'f':
		return "boolean"
	case 'n':
		return "null"
	default:
		return "number"
	}
}

func (n *node) preview(width int) string {
	t := theme.Active
	style := lipgloss.NewStyle()
	value := n.raw
	switch n.kind() {
	case "object", "array":
		braces, unit := "{}", "key"
		if n.raw[0] == '[' {
			braces, unit = "[]", "item"
		}
		value = braces
		if count := len(n.children); count > 0 {
			if count != 1 {
				unit += "s"
			}
			value = fmt.Sprintf("%s %d %s", braces, count, unit)
		}
		style = style.Foreground(t.Muted)
	case "string":
		style = style.Foreground(t.Success)
	case "null":
		style = style.Foreground(t.Muted).Italic(theme.Italic)
	case "boolean":
		style = style.Foreground(t.Secondary).Bold(theme.Bold)
	case "number":
		style = style.Foreground(t.Warning)
	}
	return style.Render(ansi.Truncate(display(value, width), width, "…"))
}

func (n *node) row(width int, selected bool) string {
	// Reserve space for the value even at the bottom of a deep branch.
	prefix := ""
	if width >= 10 {
		cursor := "  "
		if selected {
			cursor = components.Title(theme.Symbol("› ", "> "))
		}
		marker := "  "
		if n.open {
			marker = theme.Symbol("▾ ", "- ")
		} else if len(n.children) != 0 {
			marker = theme.Symbol("▸ ", "+ ")
		}
		indent := min(n.depth*2, width/4)
		prefix = cursor + strings.Repeat(" ", indent) + components.Muted(marker)
	}
	room := width - ansi.StringWidth(prefix)
	if room >= 6 {
		label := ansi.Truncate(display(n.label, room), (room-2)/2, "…")
		prefix += lipgloss.NewStyle().Foreground(theme.Active.Secondary).Render(label) + components.Muted(": ")
	}
	line := prefix + n.preview(width-ansi.StringWidth(prefix))
	if selected {
		return components.Surface(width, 1, theme.Active.Selected, line)
	}
	return line
}

func (n *node) hints(width int) string {
	action := ""
	switch {
	case n.open:
		action = "enter collapse  "
	case len(n.children) > 0:
		action = "enter expand  "
	case n.parent != nil:
		action = "h parent  "
	}
	move := ""
	if n.parent != nil || n.open {
		move = theme.Symbol("↑↓", "jk") + " move  h/l navigate  "
	}
	const copyKeys = "y value  p path  esc close"
	for _, hint := range []string{
		move + action + copyKeys,
		action + copyKeys,
		action + "y/p copy esc",
		"y value  p path  esc",
		"esc close",
	} {
		if ansi.StringWidth(hint) <= width {
			return components.Muted(hint)
		}
	}
	return components.Muted("esc")
}

// View draws the complete inspector and remembers the visible page size.
func (m *Model) View(width, height int) string {
	if width < 1 || height < 1 {
		return ""
	}
	w, h := width, height
	framed := width >= 18 && height >= 6
	if framed {
		w, h = width-4, height-2
	}
	n := m.rows[m.cursor]
	var lines []string
	if h >= 2 {
		position := fmt.Sprintf("%d/%d", m.cursor+1, len(m.rows))
		lines = append(lines, components.Across(w, components.Title("JSON inspector"), components.Muted(position)))
	}
	if h >= 4 {
		path := display(n.path(), w)
		if size := ansi.StringWidth(path); size > w {
			// Leave room for the ellipsis and a wide glyph across the cut.
			path = "…" + ansi.TruncateLeft(path, size-w+2, "")
		}
		lines = append(lines, components.Across(w, path, components.Muted(n.kind())))
	}
	m.page = h - len(lines)
	if h >= 3 {
		m.page-- // footer
	}
	start := max(0, min(m.cursor-m.page/2, len(m.rows)-m.page))
	for i := start; i < min(len(m.rows), start+m.page); i++ {
		lines = append(lines, m.rows[i].row(w, i == m.cursor))
	}
	if h >= 3 {
		for len(lines) < h-1 {
			lines = append(lines, "")
		}
		lines = append(lines, n.hints(w))
	}
	content := strings.Join(lines, "\n")
	if framed {
		return components.Panel(width, height, true, content)
	}
	return components.Surface(width, height, theme.Active.Sidebar, content)
}
