package tableview

import (
	"charm.land/bubbles/v2/tree"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/theme"
	"github.com/lealencar/lazydb/internal/tui/components"
)

// FollowMsg carries original identifiers. Display strings can contain dots,
// whitespace and escaped control characters and must never be parsed as SQL.
type FollowMsg struct{ Schema, Table string }

type link struct {
	target FollowMsg
	label  string
}

func (l link) String() string { return render.Cell(l.label) }

func (m *Model) SetForeignKeys(keys []db.ForeignKey, err error) {
	m.links = nil
	m.keys = nil
	m.linkError = ""
	if err != nil {
		m.linkError = render.Cell(err.Error())
		return
	}
	if len(keys) == 0 {
		return
	}
	m.keys = keys
	root := tree.Root(render.Cell(m.schema + "." + m.tableName))
	for _, fk := range keys {
		target := FollowMsg{fk.Schema, fk.Table}
		node := tree.Root(link{target, fk.Schema + "." + fk.Table + "  ·  " + fk.Name})
		for i, source := range fk.Columns {
			dest := "?"
			if i < len(fk.References) {
				dest = fk.References[i]
			}
			node.Child(link{target, source + theme.Symbol(" → ", " -> ") + dest})
		}
		root.Child(node)
	}
	links := tree.New(root, max(1, m.width-1), max(1, m.height-2))
	links.SetShowHelp(false)
	links.SetOpenCharacter(theme.Symbol("▾", "-"))
	links.SetClosedCharacter(theme.Symbol("▸", "+"))
	links.SetCursorCharacter(theme.Symbol("›", ">"))
	links.SetScrollOff(1)
	m.links = &links
	m.Restyle()
	links.SetYOffset(1)
}

func (m *Model) Restyle() {
	if m.links == nil {
		return
	}
	t := theme.Active
	s := tree.DefaultStyles(t.Name == theme.Dark)
	s.RootNodeStyle = lipgloss.NewStyle().Bold(theme.Bold).Foreground(t.Secondary)
	s.ParentNodeStyle = lipgloss.NewStyle().Foreground(t.Fg).Bold(theme.Bold)
	s.NodeStyle = lipgloss.NewStyle().Foreground(t.Muted)
	s.SelectedNodeStyle = lipgloss.NewStyle().Bold(theme.Bold).Foreground(t.Fg).Background(t.Selected)
	s.CursorStyle = s.CursorStyle.Foreground(t.Primary)
	s.EnumeratorStyle = lipgloss.NewStyle().Foreground(t.Border)
	s.SelectedEnumeratorStyle = lipgloss.NewStyle().Foreground(t.Primary)
	s.IndenterStyle = s.EnumeratorStyle
	s.OpenIndicatorStyle = lipgloss.NewStyle().Foreground(t.Secondary)
	m.links.SetStyles(s)
	m.links.SetYOffset(m.links.YOffset())
}

func (m *Model) linkKey(key tea.KeyMsg) tea.Cmd {
	if m.links == nil || m.err != "" || m.loading {
		return nil
	}
	if key.String() == "enter" {
		if item, ok := m.links.NodeAtCurrentOffset().GivenValue().(link); ok {
			return func() tea.Msg { return item.target }
		}
		m.links.ToggleCurrentNode()
		return nil
	}
	*m.links, _ = m.links.Update(key)
	return nil
}

func (m Model) linkView() (string, string) {
	if m.linkError != "" {
		return "Cannot load links: " + m.linkError, ""
	}
	if m.links == nil {
		return components.Muted("No outgoing foreign keys"), ""
	}
	return m.links.View(), "enter follow  ·  h/l fold  ·  backspace back"
}
