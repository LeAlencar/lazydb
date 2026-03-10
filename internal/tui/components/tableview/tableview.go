package tableview

import (
	"fmt"
	"strings"

	"github.com/atotto/clipboard"
	tea "charm.land/bubbletea/v2"
	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/table"
	"charm.land/lipgloss/v2"
	"github.com/lealencar/lazydb/internal/db"
)

const (
	TabData      = 0
	TabStructure = 1
	TabIndexes   = 2

	PageSize = 200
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

// RequestPageMsg is emitted when the user wants to navigate to a different page.
type RequestPageMsg struct {
	Schema string
	Table  string
	Page   int
}

// RefreshMsg is emitted when the user presses 'r' to refresh.
type RefreshMsg struct {
	Schema string
	Table  string
}

// CopiedMsg is emitted after a cell is copied to clipboard.
type CopiedMsg struct {
	Value string
}

// CopyErrMsg is emitted when clipboard copy fails.
type CopyErrMsg struct {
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

	// Pagination
	currentPage int
	totalRows   int

	// Spinner
	spinner spinner.Model

	// Copy feedback
	copyMsg string
}

// New creates a new tableview model.
func New() Model {
	s := spinner.New(spinner.WithSpinner(spinner.Dot))
	s.Style = lipgloss.NewStyle().Foreground(lipgloss.Color("#7C3AED"))
	return Model{
		dataTable:      newEmptyTable(),
		structureTable: newEmptyTable(),
		indexesTable:   newEmptyTable(),
		spinner:        s,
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
	tableH := h - 4 // tabs + border + pagination row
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
	m.copyMsg = ""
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
		table.WithHeight(m.height-4),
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
		table.WithHeight(m.height-4),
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
		table.WithHeight(m.height-4),
	)
}

// SetTotalRows sets the total row count for pagination display.
func (m *Model) SetTotalRows(total int) {
	m.totalRows = total
}

// SetPage sets the current page number (0-indexed).
func (m *Model) SetPage(page int) {
	m.currentPage = page
}

// SetError displays an error message.
func (m *Model) SetError(err string) {
	m.loading = false
	m.err = err
}

// Schema returns the current schema name.
func (m Model) Schema() string {
	return m.schema
}

// TableName returns the current table name.
func (m Model) TableName() string {
	return m.tableName
}

// CurrentPage returns the current page number.
func (m Model) CurrentPage() int {
	return m.currentPage
}

// TotalPages returns the total number of pages.
func (m Model) TotalPages() int {
	if m.totalRows <= 0 {
		return 1
	}
	pages := m.totalRows / PageSize
	if m.totalRows%PageSize != 0 {
		pages++
	}
	return pages
}

// Init implements tea.Model.
func (m Model) Init() tea.Cmd {
	return m.spinner.Tick
}

// Update implements tea.Model.
func (m Model) Update(msg tea.Msg) (Model, tea.Cmd) {
	// Always update spinner
	if m.loading {
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		if cmd != nil {
			return m, cmd
		}
	}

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
		case "n":
			if m.schema != "" && m.tableName != "" && m.currentPage < m.TotalPages()-1 {
				return m, func() tea.Msg {
					return RequestPageMsg{
						Schema: m.schema,
						Table:  m.tableName,
						Page:   m.currentPage + 1,
					}
				}
			}
			return m, nil
		case "p":
			if m.schema != "" && m.tableName != "" && m.currentPage > 0 {
				return m, func() tea.Msg {
					return RequestPageMsg{
						Schema: m.schema,
						Table:  m.tableName,
						Page:   m.currentPage - 1,
					}
				}
			}
			return m, nil
		case "r":
			if m.schema != "" && m.tableName != "" {
				return m, func() tea.Msg {
					return RefreshMsg{
						Schema: m.schema,
						Table:  m.tableName,
					}
				}
			}
			return m, nil
		case "y":
			if m.activeTab == TabData {
				row := m.dataTable.SelectedRow()
				cursor := m.dataTable.Cursor()
				if row != nil && cursor >= 0 && cursor < len(row) {
					val := row[cursor]
					return m, func() tea.Msg {
						err := clipboard.WriteAll(val)
						if err != nil {
							return CopyErrMsg{Err: err}
						}
						return CopiedMsg{Value: val}
					}
				}
			}
			return m, nil
		}

	case CopiedMsg:
		m.copyMsg = "Copied!"
		return m, nil

	case CopyErrMsg:
		m.copyMsg = "Copy failed"
		return m, nil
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

	if m.copyMsg != "" {
		copyStyle := lipgloss.NewStyle().
			Foreground(lipgloss.Color("#10B981")).
			MarginLeft(2)
		header.WriteString(copyStyle.Render(m.copyMsg))
	}

	var body string
	if m.loading {
		body = m.spinner.View() + " Loading..."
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

	// Pagination footer for Data tab
	var footer string
	if m.activeTab == TabData && m.schema != "" && !m.loading {
		start := m.currentPage*PageSize + 1
		end := start + PageSize - 1
		if m.totalRows > 0 && end > m.totalRows {
			end = m.totalRows
		}
		if m.totalRows > 0 {
			footer = lipgloss.NewStyle().Foreground(lipgloss.Color("#6B7280")).Render(
				fmt.Sprintf("Showing %d–%d of %d rows  (n/p: next/prev page)", start, end, m.totalRows),
			)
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

	content := header.String() + "\n" + body
	if footer != "" {
		content += "\n" + footer
	}

	return containerStyle.Render(content)
}
