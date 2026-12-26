package tableview

import (
	"fmt"
	"strings"

	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/tui/components"
	"github.com/lealencar/lazydb/internal/tui/components/grid"

	"charm.land/lipgloss/v2"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/theme"
)

const (
	TabData      = 0
	TabStructure = 1
	TabIndexes   = 2

	PageSize = 200
)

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

type CopiedMsg = grid.CopiedMsg
type CopyErrMsg = grid.CopyErrMsg

type Model struct {
	grids     [3]grid.Model
	activeTab int
	schema    string
	tableName string
	focused   bool
	width     int
	height    int
	loading   bool
	err       string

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
	return Model{spinner: s}
}

func (m *Model) SetSize(w, h int) { m.width, m.height = w, h }

// SetFocused sets whether the tableview has focus.
func (m *Model) SetFocused(focused bool) {
	m.focused = focused
}

// SetLoading marks the view as loading new data.
func (m *Model) SetLoading(schema, tableName string) {
	if m.schema != schema || m.tableName != tableName {
		m.totalRows, m.currentPage = 0, 0
		m.activeTab = TabData
	}
	m.schema = schema
	m.tableName = tableName
	m.loading = true
	m.err = ""
	m.copyMsg = ""
}

func (m *Model) SetData(result *db.QueryResult) {
	m.loading = false
	m.grids[TabData] = grid.New(result)
}

func (m *Model) SetStructure(columns []db.ColumnInfo) {
	m.grids[TabStructure] = grid.New(render.Columns(columns))
}

func (m *Model) SetIndexes(indexes []db.IndexInfo) {
	m.grids[TabIndexes] = grid.New(render.Indexes(indexes))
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
		case "1", "2", "3":
			m.activeTab = int(msg.String()[0] - '1')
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
		default:
			if m.loading || m.err != "" {
				return m, nil
			}
			cmd := m.grids[m.activeTab].Key(msg.String(), m.width-4, m.height-4)
			return m, cmd
		}

	case CopiedMsg:
		m.copyMsg = "Copied!"
		return m, nil

	case CopyErrMsg:
		m.copyMsg = "Copy failed"
		return m, nil
	}

	return m, nil
}

func (m Model) View() string {
	w, h := max(1, m.width-4), max(1, m.height-4)
	t := theme.Active
	if m.schema == "" && m.err == "" && !m.loading {
		content := components.Title("lazydb") + "\n\n" +
			"Select a table in Explorer\n" + components.Muted("/  filter   ·   :  write SQL   ·   ?  help")
		return components.Panel(m.width, m.height, m.focused, content)
	}
	var tabs []string
	for i, label := range []string{"1:Data", "2:Structure", "3:Indexes"} {
		if w < 48 {
			label = []string{"1", "2", "3"}[i]
		}
		if i == m.activeTab {
			tabs = append(tabs, components.Title("["+label+"]"))
		} else {
			tabs = append(tabs, components.Muted(label))
		}
	}
	header := strings.Join(tabs, "  ") + "   " + lipgloss.NewStyle().Bold(true).Foreground(t.Secondary).Render(render.Cell(m.schema+"."+m.tableName))
	if m.copyMsg != "" {
		header += "  " + m.copyMsg
	}
	var body, footer string
	switch {
	case m.loading:
		body = m.spinner.View() + " Loading..."
	case m.err != "":
		body = lipgloss.NewStyle().Foreground(t.Error).Render(ansi.Hardwrap("Error: "+render.Cell(m.err), w, true))
	default:
		g := m.grids[m.activeTab]
		body = g.View(w, h)
		footer = g.Position()
		if g.Data != nil && len(g.Data.Rows) == 0 {
			footer = "0 rows"
		}
		if m.activeTab == TabData && m.totalRows > 0 && g.Data != nil {
			first := m.currentPage*PageSize + 1
			end := min(first+len(g.Data.Rows)-1, m.totalRows)
			page := fmt.Sprintf("Showing %d–%d of %d rows", first, end, m.totalRows)
			if ansi.StringWidth(page+"  ·  "+footer) > w {
				page = fmt.Sprintf("%d–%d/%d", first, end, m.totalRows)
			}
			footer = page + "  ·  " + footer
		}
	}
	body += strings.Repeat("\n", max(0, h-1-strings.Count(body, "\n")))
	return components.Panel(m.width, m.height, m.focused, header+"\n"+body+"\n"+components.Muted(footer))
}
