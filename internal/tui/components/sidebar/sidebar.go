package sidebar

import (
	"fmt"
	"strings"

	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/theme"
	"github.com/lealencar/lazydb/internal/tui/components"
)

type TableSelectedMsg struct{ Schema, Table string }

type SchemaEntry struct {
	Name   string
	Tables []db.TableInfo
}

type entry struct {
	schema string
	name   string // empty for schema headings
	view   bool
}

type Model struct {
	schemas               []SchemaEntry
	collapsed             map[string]bool
	items                 []entry
	filter                textinput.Model
	spinner               spinner.Model
	focused, loading      bool
	width, height, cursor int
}

func New() Model {
	input := textinput.New()
	input.Prompt = "/ "
	input.Placeholder = "Filter tables"
	return Model{collapsed: make(map[string]bool), filter: input, spinner: spinner.New(spinner.WithSpinner(spinner.Dot))}
}

func (m *Model) SetFocused(v bool) { m.focused = v }
func (m *Model) SetSize(w, h int) {
	m.width, m.height = w, h
	m.filter.SetWidth(max(1, w-7))
}

func (m *Model) StartLoading() tea.Cmd {
	m.loading = true
	return m.spinner.Tick
}

func (m *Model) SetSchemas(schemas []SchemaEntry) {
	m.schemas = schemas
	m.loading = false
	m.cursor = 0
	m.rebuild()
}

func (m *Model) rebuild() {
	m.items = nil
	filter := strings.ToLower(m.filter.Value())
	for _, schema := range m.schemas {
		if filter == "" {
			m.items = append(m.items, entry{schema: schema.Name})
			if m.collapsed[schema.Name] {
				continue
			}
		}
		for _, table := range schema.Tables {
			if filter == "" || strings.Contains(strings.ToLower(schema.Name+"."+table.Name), filter) {
				m.items = append(m.items, entry{schema.Name, table.Name, table.IsView})
			}
		}
	}
	m.cursor = max(0, min(len(m.items)-1, m.cursor))
}

func (m Model) Filtering() bool { return m.filter.Focused() }

func (m Model) SelectedTable() (TableSelectedMsg, bool) {
	if len(m.items) == 0 || m.items[m.cursor].name == "" {
		return TableSelectedMsg{}, false
	}
	e := m.items[m.cursor]
	return TableSelectedMsg{e.schema, e.name}, true
}

func (m Model) Update(msg tea.Msg) (Model, tea.Cmd) {
	if _, ok := msg.(spinner.TickMsg); ok && m.loading {
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		return m, cmd
	}
	key, pressed := msg.(tea.KeyPressMsg)
	if m.Filtering() {
		if pressed {
			switch key.String() {
			case "esc":
				m.filter.Blur()
				m.filter.Reset()
				m.rebuild()
				return m, nil
			case "enter":
				m.filter.Blur()
			case "up", "down":
			default:
				pressed = false
			}
		}
		if !pressed {
			var cmd tea.Cmd
			prev := m.filter.Value()
			m.filter, cmd = m.filter.Update(msg)
			if prev != m.filter.Value() {
				m.cursor = 0
				m.rebuild()
			}
			return m, cmd
		}
	}
	if !pressed {
		return m, nil
	}
	switch key.String() {
	case "/":
		cmd := m.filter.Focus()
		return m, cmd
	case "up", "k":
		m.cursor = max(0, m.cursor-1)
	case "down", "j":
		m.cursor = max(0, min(len(m.items)-1, m.cursor+1))
	case "g", "home":
		m.cursor = 0
	case "G", "end":
		m.cursor = max(0, len(m.items)-1)
	case "left", "h", "esc":
		if m.filter.Value() != "" {
			m.filter.Reset()
			m.rebuild()
		} else if len(m.items) > 0 {
			e := m.items[m.cursor]
			if e.name != "" {
				for m.cursor > 0 && m.items[m.cursor].name != "" {
					m.cursor--
				}
			} else {
				m.collapsed[e.schema] = true
				m.rebuild()
			}
		}
	case "enter", "right", "l":
		if sel, ok := m.SelectedTable(); ok {
			return m, func() tea.Msg { return sel }
		}
		if len(m.items) > 0 {
			s := m.items[m.cursor].schema
			m.collapsed[s] = key.String() == "enter" && !m.collapsed[s]
			m.rebuild()
		}
	}
	return m, nil
}

func (m Model) View() string {
	t := theme.Active
	title := components.Title("Explorer")
	if m.Filtering() {
		title = m.filter.View()
	} else if m.filter.Value() != "" {
		title = "/ " + m.filter.Value()
	}
	lines := []string{title}
	switch {
	case m.loading:
		lines = append(lines, m.spinner.View()+" Loading…")
	case len(m.items) == 0:
		lines = append(lines, components.Muted("No matches"))
	default:
		h := max(1, m.height-3)
		start := max(0, min(m.cursor-h/2, len(m.items)-h))
		for i := start; i < min(start+h, len(m.items)); i++ {
			e := m.items[i]
			label := "▾ " + e.schema
			style := lipgloss.NewStyle().Foreground(t.Secondary).Bold(true)
			if e.name != "" {
				icon := "·"
				if e.view {
					icon = "◇"
				}
				label = fmt.Sprintf("  %s %s", icon, e.name)
				if m.filter.Value() != "" {
					label = "  " + e.schema + "." + e.name
				}
				style = lipgloss.NewStyle()
			} else if m.collapsed[e.schema] {
				label = "▸ " + e.schema
			}
			if i == m.cursor {
				style = style.Background(t.Selected).Foreground(t.Fg).Bold(true)
				label = "› " + strings.TrimPrefix(label, "  ")
			}
			lines = append(lines, style.Render(render.Cell(label)))
		}
	}
	return components.Panel(m.width, m.height, m.focused, strings.Join(lines, "\n"))
}
