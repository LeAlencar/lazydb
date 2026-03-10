package tableview

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/bubbles/v2/table"
	"charm.land/lipgloss/v2"
	"github.com/lealencar/lazydb/internal/db"
)

const (
	TabData      = 0
	TabStructure = 1
	TabIndexes   = 2
)

// TableDataMsg carries the query result for the Data tab.
type TableDataMsg struct {
	Result *db.QueryResult
}

// TableStructureMsg carries column info for the Structure tab.
type TableStructureMsg struct {
	Columns []db.ColumnInfo
}

// TableIndexesMsg carries index info for the Indexes tab.
type TableIndexesMsg struct {
	Indexes []db.IndexInfo
}

// TableErrMsg carries an error from any table loading operation.
type TableErrMsg struct {
	Err error
}

// Model is the main panel component for displaying table data, structure, and indexes.
type Model struct {
	dataTable      table.Model
	structureTable table.Model
	indexesTable    table.Model
	activeTab      int
	schema         string
	tableName      string
	focused        bool
	width          int
	height         int
	loading        bool
	err            string
}

// New creates a new tableview model.
func New() Model {
	return Model{
		dataTable:      newEmptyTable(),
		structureTable: newEmptyTable(),
		indexesTable:   newEmptyTable(),
	}
}

func newEmptyTable() table.Model {
	return table.New(
		table.WithColumns([]table.Column{}),
		table.WithRows([]table.Row{}),
		table.WithFocused(false),
	)
}

// SetSize updates the dimensions available for rendering.
func (m *Model) SetSize(w, h int) {
	m.width = w
	m.height = h
	tableH := h - 3 // tabs + border
	m.dataTable.SetWidth(w)
	m.dataTable.SetHeight(tableH)
	m.structureTable.SetWidth(w)
	m.structureTable.SetHeight(tableH)
	m.indexesTable.SetWidth(w)
	m.indexesTable.SetHeight(tableH)
}

// SetFocused sets whether the tableview has focus.
func (m *Model) SetFocused(focused bool) {
	m.focused = focused
}

// SetLoading marks the view as loading new data.
func (m *Model) SetLoading(schema, tableName string) {
	m.schema = schema
	m.tableName = tableName
	m.loading = true
	m.err = ""
}

// SetData populates the Data tab.
func (m *Model) SetData(result *db.QueryResult) {
	m.loading = false
	if result == nil || len(result.Columns) == 0 {
		m.dataTable = newEmptyTable()
		return
	}

	colWidth := m.width / len(result.Columns)
	if colWidth < 10 {
		colWidth = 10
	}
	if colWidth > 30 {
		colWidth = 30
	}

	cols := make([]table.Column, len(result.Columns))
	for i, c := range result.Columns {
		cols[i] = table.Column{Title: c, Width: colWidth}
	}

	rows := make([]table.Row, len(result.Rows))
	for i, r := range result.Rows {
		rows[i] = table.Row(r)
	}

	m.dataTable = table.New(
		table.WithColumns(cols),
		table.WithRows(rows),
		table.WithFocused(m.activeTab == TabData),
		table.WithWidth(m.width),
		table.WithHeight(m.height-3),
	)
}

// SetStructure populates the Structure tab.
func (m *Model) SetStructure(columns []db.ColumnInfo) {
	cols := []table.Column{
		{Title: "Column", Width: 20},
		{Title: "Type", Width: 18},
		{Title: "Nullable", Width: 10},
		{Title: "Default", Width: 20},
		{Title: "PK", Width: 5},
	}

	rows := make([]table.Row, len(columns))
	for i, c := range columns {
		nullable := "NO"
		if c.IsNullable {
			nullable = "YES"
		}
		pk := ""
		if c.IsPrimary {
			pk = "PK"
		}
		rows[i] = table.Row{c.Name, c.DataType, nullable, c.Default, pk}
	}

	m.structureTable = table.New(
		table.WithColumns(cols),
		table.WithRows(rows),
		table.WithFocused(m.activeTab == TabStructure),
		table.WithWidth(m.width),
		table.WithHeight(m.height-3),
	)
}

// SetIndexes populates the Indexes tab.
func (m *Model) SetIndexes(indexes []db.IndexInfo) {
	cols := []table.Column{
		{Title: "Index Name", Width: 30},
		{Title: "Columns", Width: 30},
		{Title: "Unique", Width: 8},
	}

	rows := make([]table.Row, len(indexes))
	for i, idx := range indexes {
		unique := "NO"
		if idx.IsUnique {
			unique = "YES"
		}
		rows[i] = table.Row{idx.Name, strings.Join(idx.Columns, ", "), unique}
	}

	m.indexesTable = table.New(
		table.WithColumns(cols),
		table.WithRows(rows),
		table.WithFocused(m.activeTab == TabIndexes),
		table.WithWidth(m.width),
		table.WithHeight(m.height-3),
	)
}

// SetError displays an error message.
func (m *Model) SetError(err string) {
	m.loading = false
	m.err = err
}

// Init implements tea.Model.
func (m Model) Init() tea.Cmd {
	return nil
}

// Update implements tea.Model.
func (m Model) Update(msg tea.Msg) (Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		switch msg.String() {
		case "1":
			m.activeTab = TabData
			m.dataTable.Focus()
			m.structureTable.Blur()
			m.indexesTable.Blur()
			return m, nil
		case "2":
			m.activeTab = TabStructure
			m.dataTable.Blur()
			m.structureTable.Focus()
			m.indexesTable.Blur()
			return m, nil
		case "3":
			m.activeTab = TabIndexes
			m.dataTable.Blur()
			m.structureTable.Blur()
			m.indexesTable.Focus()
			return m, nil
		}
	}

	var cmd tea.Cmd
	switch m.activeTab {
	case TabData:
		m.dataTable, cmd = m.dataTable.Update(msg)
	case TabStructure:
		m.structureTable, cmd = m.structureTable.Update(msg)
	case TabIndexes:
		m.indexesTable, cmd = m.indexesTable.Update(msg)
	}
	return m, cmd
}

// View implements tea.Model.
func (m Model) View() string {
	activeStyle := lipgloss.NewStyle().
		Bold(true).
		Foreground(lipgloss.Color("#7C3AED")).
		Padding(0, 1)

	inactiveStyle := lipgloss.NewStyle().
		Foreground(lipgloss.Color("#6B7280")).
		Padding(0, 1)

	tabs := []string{"Data", "Structure", "Indexes"}
	var header strings.Builder
	for i, t := range tabs {
		label := fmt.Sprintf("%d:%s", i+1, t)
		if i == m.activeTab {
			header.WriteString(activeStyle.Render("[" + label + "]"))
		} else {
			header.WriteString(inactiveStyle.Render(" " + label + " "))
		}
	}

	if m.schema != "" && m.tableName != "" {
		titleStyle := lipgloss.NewStyle().
			Foreground(lipgloss.Color("#06B6D4")).
			Bold(true).
			MarginLeft(2)
		header.WriteString(titleStyle.Render(m.schema + "." + m.tableName))
	}

	var body string
	if m.loading {
		body = lipgloss.NewStyle().Foreground(lipgloss.Color("#6B7280")).Render("Loading...")
	} else if m.err != "" {
		body = lipgloss.NewStyle().Foreground(lipgloss.Color("#EF4444")).Render("Error: " + m.err)
	} else {
		switch m.activeTab {
		case TabData:
			body = m.dataTable.View()
		case TabStructure:
			body = m.structureTable.View()
		case TabIndexes:
			body = m.indexesTable.View()
		}
	}

	borderColor := lipgloss.Color("#374151")
	if m.focused {
		borderColor = lipgloss.Color("#7C3AED")
	}
	containerStyle := lipgloss.NewStyle().
		BorderStyle(lipgloss.RoundedBorder()).
		BorderForeground(borderColor).
		Padding(0, 1)

	if m.width > 0 {
		containerStyle = containerStyle.Width(m.width - 2)
	}

	return containerStyle.Render(header.String() + "\n" + body)
}
