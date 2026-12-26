package tui

import (
	"strings"

	"charm.land/bubbles/v2/help"
	"charm.land/bubbles/v2/key"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/lealencar/lazydb/internal/theme"
	"github.com/lealencar/lazydb/internal/tui/components"
)

func hint(label, action string) key.Binding {
	return key.NewBinding(key.WithKeys(label), key.WithHelp(label, action))
}

var (
	showKeys     = hint("?", "help")
	explorerKeys = []key.Binding{hint("/", "filter"), hint("enter", "open"), hint("h/l", "fold/unfold"), hint("r", "refresh")}
	gridKeys     = []key.Binding{hint("hjkl", "move"), hint("enter", "record"), hint("y", "copy"), hint("g/G", "first/last"), hint("pgup/dn", "scroll")}
	tableKeys    = []key.Binding{hint("1/2/3", "data/structure/indexes"), hint("n/p", "next/prev page"), hint("r", "refresh")}
	editorKeys   = []key.Binding{hint("F5", "run"), hint("ctrl+o", "results"), hint("ctrl+f", "expand"), hint("esc", "close"), hint("ctrl+enter", "run"), hint("ctrl+p/n", "history"), hint("ctrl+r", "clear"), hint("ctrl+x", "cancel query")}
	globalKeys   = []key.Binding{showKeys, hint(":", "SQL"), hint("tab", "panel"), hint("shift+tab", "previous panel"), hint("c", "connect"), hint("t", "theme"), hint("q", "quit"), hint("F1", "help anywhere"), hint("ctrl+c", "quit")}
)

func helpModel() help.Model {
	h := help.New()
	t := theme.Active
	h.Styles.ShortKey = lipgloss.NewStyle().Bold(true).Foreground(t.Secondary)
	h.Styles.ShortDesc = lipgloss.NewStyle().Foreground(t.Muted)
	h.Styles.ShortSeparator = lipgloss.NewStyle().Foreground(t.Border)
	h.ShortSeparator = "  "
	h.Styles.FullKey = h.Styles.ShortKey
	h.Styles.FullDesc = lipgloss.NewStyle().Foreground(t.Fg)
	return h
}

func (m Model) shortHelp() string {
	h := helpModel()
	h.SetWidth(m.width - 2)
	var keys []key.Binding
	switch {
	case m.sidebar.Filtering():
		keys = []key.Binding{hint("↑↓", "move"), hint("enter", "open"), hint("esc", "clear")}
	case m.activePanel == panelQuery && m.queryeditor.Browsing():
		keys = append([]key.Binding{hint("esc", "edit")}, gridKeys...)
	case m.activePanel == panelQuery:
		keys = append([]key.Binding{hint("F1", "help")}, editorKeys...)
	case m.activePanel == panelMain:
		keys = append([]key.Binding{showKeys}, gridKeys[:3]...)
		keys = append(keys, tableKeys...)
	default:
		keys = append(keys, globalKeys[:3]...)
		keys = append(keys, explorerKeys...)
		keys = append(keys, globalKeys[4:7]...)
	}
	return " " + ansi.Truncate(h.ShortHelpView(keys), m.width-2, "…")
}

func (m Model) helpLines() []string {
	h := helpModel()
	group := func(name string, keys []key.Binding) string {
		return components.Title(name) + "\n" + h.FullHelpView([][]key.Binding{keys})
	}
	left := group("Navigation", globalKeys) + "\n\n" + group("Explorer", explorerKeys)
	right := group("Query Editor", editorKeys) + "\n\n" + group("Results", gridKeys) + "\n\n" + group("Table", tableKeys)
	if m.width >= 68 {
		return strings.Split(lipgloss.JoinHorizontal(lipgloss.Top, lipgloss.NewStyle().Width(m.width/2-2).Render(left), right), "\n")
	}
	return strings.Split(left+"\n\n"+right, "\n")
}

func (m Model) maxHelpOffset() int { return max(0, len(m.helpLines())-(m.height-4)) }

func (m Model) helpView() string {
	lines := m.helpLines()
	h := m.height - 4
	start := min(m.helpOffset, max(0, len(lines)-h))
	title := components.Title("Keyboard shortcuts") + "  " + components.Muted("esc close")
	footer := "F1 opens help while typing"
	if h < len(lines) {
		footer = "↑↓ scroll  ·  esc close"
	}
	return components.Panel(m.width, m.height, true, title+"\n"+strings.Join(lines[start:min(len(lines), start+h)], "\n")+"\n"+components.Muted(footer))
}
