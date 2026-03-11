package sidebar

import (
	"fmt"

	tea "charm.land/bubbletea/v2"
	"charm.land/bubbles/v2/list"
	"charm.land/lipgloss/v2"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/tui/theme"
)

// schemaItem implements list.Item for schema entries.
type schemaItem struct {
	name string
}

func (i schemaItem) Title() string       { return "  " + i.name }
func (i schemaItem) Description() string { return "" }
func (i schemaItem) FilterValue() string { return i.name }

// tableItem implements list.Item for table/view entries.
type tableItem struct {
	info db.TableInfo
}

func (i tableItem) Title() string {
	icon := "T"
	if i.info.IsView {
		icon = "V"
	}
	return fmt.Sprintf("    [%s] %s", icon, i.info.Name)
}
func (i tableItem) Description() string { return "" }
func (i tableItem) FilterValue() string { return i.info.Name }

// TableSelectedMsg is emitted when the user selects a table in the sidebar.
type TableSelectedMsg struct {
	Schema string
	Table  string
}

// SchemaEntry holds a schema name and its tables.
type SchemaEntry struct {
	Name   string
	Tables []db.TableInfo
}

// Model is the sidebar component showing the database/schema/table tree.
type Model struct {
	list    list.Model
	schemas []SchemaEntry
	focused bool
	width   int
	height  int
}

// New creates a new sidebar model.
func New() Model {
	delegate := list.NewDefaultDelegate()
	delegate.ShowDescription = false
	l := list.New([]list.Item{}, delegate, 0, 0)
	l.Title = "Explorer"
	l.SetShowHelp(false)
	l.SetShowStatusBar(false)
	l.SetFilteringEnabled(false)
	return Model{list: l}
}

// SetFocused sets whether the sidebar has focus.
func (m *Model) SetFocused(focused bool) {
	m.focused = focused
}

// SetSize updates the dimensions available for rendering.
func (m *Model) SetSize(w, h int) {
	m.width = w
	m.height = h
	m.list.SetSize(w, h)
}

// SetSchemas replaces the sidebar tree with the given schemas and their tables.
func (m *Model) SetSchemas(schemas []SchemaEntry) {
	m.schemas = schemas
	var items []list.Item
	for _, s := range schemas {
		items = append(items, schemaItem{name: s.Name})
		for _, t := range s.Tables {
			items = append(items, tableItem{info: t})
		}
	}
	m.list.SetItems(items)
}

// SelectedTable returns a TableSelectedMsg if the cursor is on a table item.
func (m Model) SelectedTable() (TableSelectedMsg, bool) {
	item, ok := m.list.SelectedItem().(tableItem)
	if !ok {
		return TableSelectedMsg{}, false
	}
	return TableSelectedMsg{Schema: item.info.Schema, Table: item.info.Name}, true
}

// Init implements tea.Model.
func (m Model) Init() tea.Cmd {
	return nil
}

// Update implements tea.Model.
func (m Model) Update(msg tea.Msg) (Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		if msg.String() == "enter" {
			if sel, ok := m.SelectedTable(); ok {
				return m, func() tea.Msg { return sel }
			}
		}
	}

	var cmd tea.Cmd
	m.list, cmd = m.list.Update(msg)
	return m, cmd
}

// View implements tea.Model.
func (m Model) View() string {
	t := theme.Active
	borderColor := t.Border
	if m.focused {
		borderColor = t.Primary
	}
	style := lipgloss.NewStyle().
		BorderStyle(lipgloss.RoundedBorder()).
		BorderForeground(borderColor).
		Padding(0, 1)

	if m.width > 0 {
		style = style.Width(m.width - 2) // account for border
	}

	return style.Render(m.list.View())
}
