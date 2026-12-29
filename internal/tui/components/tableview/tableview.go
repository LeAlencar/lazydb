package tableview

import (
	"fmt"
	"slices"
	"strings"

	"charm.land/bubbles/v2/tree"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/theme"
	"github.com/lealencar/lazydb/internal/tui/components"
	"github.com/lealencar/lazydb/internal/tui/components/grid"
)

const (
	TabData      = 0
	TabStructure = 1
	TabIndexes   = 2
	TabLinks     = 3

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
	loadState
	grids           [3]grid.Model
	links           *tree.Model
	keys            []db.ForeignKey
	related         *db.QueryResult
	source          *db.QueryResult
	filter          string
	pinned          string
	query           db.TableQuery
	pending         *Bookmark
	linkError       string
	indexError      string
	metadataLoading bool
	activeTab       int
	schema          string
	tableName       string
	focused         bool
	width           int
	height          int

	// Pagination
	columns     []db.ColumnInfo
	cursor      db.PageCursor
	currentPage int
	totalRows   int

	// Copy feedback
	copyMsg string
}

// New creates a new tableview model.
func New() Model { return Model{} }

func (m *Model) SetSize(w, h int) {
	if m.width == w && m.height == h {
		return
	}
	m.width, m.height = w, h
	if m.links != nil {
		m.links.SetSize(max(1, w-1), max(1, h-2))
		m.links.SetYOffset(m.links.YOffset())
	}
}

func (m Model) Record() (grid.Model, []db.ForeignKey) {
	if m.Blocked() {
		return grid.Model{}, nil
	}
	return m.grids[TabData], m.keys
}

func (m *Model) SelectTab(tab int) { m.activeTab = tab }
func (m Model) ActiveTab() int     { return m.activeTab }
func (m Model) ShowingLinks() bool { return m.activeTab == TabLinks }

// ActiveGrid includes the Columns and Indexes tabs when their rows are visible.
func (m *Model) ActiveGrid() *grid.Model {
	if m.Blocked() || m.ShowingLinks() || m.activeTab == TabIndexes && (m.metadataLoading || m.indexError != "") {
		return nil
	}
	return &m.grids[m.activeTab]
}

// BrowseGrid exposes the current grid only while its cells are on screen.
func (m *Model) BrowseGrid() *grid.Model {
	g := m.ActiveGrid()
	if g == nil || g.ColumnCount() == 0 || g.Detail() {
		return nil
	}
	return g
}

// SetFocused sets whether the tableview has focus.
func (m *Model) SetFocused(focused bool) {
	m.focused = focused
}

// SetLoading marks the view as loading new data.
func (m *Model) SetLoading(schema, tableName string) {
	m.pending = nil
	m.grids[TabData].EditHighlight = nil
	if m.cancelled || m.err != "" {
		// Retrying a failed page must not redisplay old rows.
		m.source, m.grids[TabData] = nil, grid.Model{}
	}
	if m.schema != schema || m.tableName != tableName {
		m.grids = [3]grid.Model{}
		m.source, m.related = nil, nil
		m.totalRows, m.currentPage = 0, 0
		m.columns, m.cursor = nil, db.PageCursor{}
		m.filter = ""
		m.pinned = ""
		m.query = db.TableQuery{}
		m.activeTab = TabData
	}
	m.schema = schema
	m.tableName = tableName
	m.loadState = loadState{loading: true}
	m.copyMsg = ""
}

func (m *Model) SetData(result *db.QueryResult) {
	m.loadState = loadState{}
	m.pending = nil
	m.source = result
	m.filter = ""
	m.replaceRows(result)
	if result != nil && m.grids[TabData].Pinned() < 0 {
		m.pinned = ""
	}
}

func (m *Model) SetStructure(columns []db.ColumnInfo) {
	m.columns = columns
	m.grids[TabStructure] = grid.New(render.Columns(columns))
}

// LoadedColumns retains the page's descriptor even after cache eviction.
// Match by name before applying the data grid's visibility and order.
func (m Model) LoadedColumns() []db.ColumnInfo { return slices.Clone(m.columns) }

func (m *Model) StartMetadata() {
	m.metadataLoading = true
	m.indexError = ""
	m.links = nil
	m.keys = nil
}

func (m *Model) SetIndexError(err error) {
	m.indexError = render.Cell(err.Error())
}

func (m *Model) SetIndexes(indexes []db.IndexInfo) {
	m.metadataLoading = false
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
	m.loadState = loadState{err: err}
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

// A one-row lookahead distinguishes a full last page from a real next page
// even when an exact count is disabled, unavailable or stale.
func (m Model) canAdvance() bool {
	if m.source != nil {
		return m.source.Truncated
	}
	return m.currentPage < m.TotalPages()-1
}

// Update implements tea.Model.
func (m Model) Update(msg tea.Msg) (Model, tea.Cmd) {
	if g := m.ActiveGrid(); g != nil && g.FieldInput(msg) {
		return m, nil
	}
	switch msg := msg.(type) {
	case tea.KeyMsg:
		switch msg.String() {
		case "1", "2", "3", "4":
			m.SelectTab(int(msg.String()[0] - '1'))
			return m, nil
		case "P":
			if _, pressed := msg.(tea.KeyPressMsg); pressed {
				m.TogglePin()
			}
			return m, nil
		case "n":
			if m.activeTab != TabData || m.Blocked() {
				return m, nil
			}
			if m.schema != "" && m.tableName != "" && m.canAdvance() {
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
			if m.activeTab != TabData || m.loading || m.grids[TabData].Detail() {
				return m, nil
			}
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
			if m.Blocked() || (m.metadataLoading && m.activeTab >= TabIndexes) {
				return m, nil
			}
			if m.ShowingLinks() {
				return m, m.linkKey(msg)
			}
			cmd := m.grids[m.activeTab].Key(msg.String(), m.width-1, m.height-2)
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

func (m Model) tabs() []string {
	t := theme.Active
	labels := []string{"1 Data", "2 Columns", "3 Indexes", "4 Links"}
	if m.width < 52 {
		labels = []string{"1 Data", "2 Cols", "3 Idx", "4 Links"}
	}
	for i, label := range labels {
		if m.width < 40 && i != m.activeTab {
			label = label[:1]
		}
		left, right := " ", " "
		style := lipgloss.NewStyle().Foreground(t.Muted)
		if i == m.activeTab {
			style = style.Bold(theme.Bold).Foreground(t.Primary)
			if m.focused {
				left, right = "[", "]"
				style = style.Reverse(true)
			}
		}
		labels[i] = style.Render(left + label + right)
	}
	return labels
}

func (m *Model) Click(x, y int) {
	if m.tableName == "" {
		return
	}
	if y == 0 {
		left := 0
		for i, label := range m.tabs() {
			right := left + ansi.StringWidth(label)
			if x >= left && x < right {
				m.SelectTab(i)
				return
			}
			left = right + 1
		}
		return
	}
	if m.Blocked() || y < 1 || y >= m.height-1 {
		return
	}
	if m.ShowingLinks() {
		if m.links != nil {
			m.links.SetYOffset(m.links.ViewportYOffset() + y - 1)
		}
		return
	}
	m.grids[m.activeTab].Click(x, y-1, m.width-1, m.height-2)
}

func (m Model) header(marker string) string {
	tabs := strings.Join(m.tabs(), " ")
	right := render.Cell(m.schema + "." + m.tableName)
	if d := m.grids[TabData].Data; d != nil && !m.Blocked() && m.activeTab == TabData {
		count := d.Summary()
		if m.totalRows > 1 {
			count = db.RowCountLabel(m.totalRows)
		} else if d.Truncated || m.currentPage > 0 {
			count = fmt.Sprintf("page %d", m.currentPage+1)
			if d.Truncated {
				count += " +"
			}
		}
		if m.filter != "" {
			count = fmt.Sprintf("%d / %s", len(d.Rows), db.RowCountLabel(len(m.source.Rows)))
		}
		if m.width >= ansi.StringWidth(tabs+right+count)+8 {
			right += "   " + count
		} else {
			right = count
		}
	}
	if m.copyMsg != "" {
		right = m.copyMsg
	}
	line := components.Across(m.width-1, tabs, components.Muted(right))
	if marker != "" {
		// Use only the existing gap. The tab hit boxes, title and count
		// stay in exactly the same cells throughout the move.
		gap := m.width - 1 - ansi.StringWidth(tabs+right)
		if gap < 2 {
			line = tabs + components.Title(marker)
		} else if pad := gap - ansi.StringWidth(marker) - 1; pad >= 0 {
			line = tabs + strings.Repeat(" ", pad) + components.Title(marker) + " " + components.Muted(right)
		}
	}
	return components.Surface(m.width, 1, theme.Active.Bar, line)
}

func (m Model) View() string { return m.ViewWithNavigation("n", "") }

func (m Model) ViewWithNavigation(next, marker string) string {
	w, h := max(1, m.width-1), max(1, m.height-2)
	t := theme.Active
	if m.schema == "" && m.err == "" && !m.loading {
		content := components.Title("Browse tables") + "\n\n" +
			components.Title("   /   ") + "Find a table or view\n" +
			components.Title(" enter ") + "Open the selection\n" +
			components.Title("   :   ") + "Write a query\n" +
			components.Title("ctrl+k ") + "Command palette"
		return components.Surface(m.width, m.height, t.Bg, lipgloss.Place(w, m.height, lipgloss.Center, lipgloss.Center, content))
	}
	var body, footer string
	switch {
	case m.loading:
		body, footer = m.loadingView(w, h)
	case m.cancelled:
		body = components.Muted(" Table load cancelled")
	case m.err != "":
		body = lipgloss.NewStyle().Foreground(t.Error).Render(ansi.Hardwrap("Error: "+render.Cell(m.err), w, true))
	case m.activeTab >= TabIndexes && m.metadataLoading:
		body = components.Muted("Reading catalog…")
	case m.activeTab == TabIndexes && m.indexError != "":
		body = "Cannot load indexes: " + m.indexError
	case m.ShowingLinks():
		body, footer = m.linkView()
	default:
		g := m.grids[m.activeTab]
		if m.focused {
			body = g.View(w, h)
		} else {
			body = g.UnfocusedView(w, h)
		}
		if g.Data != nil && len(g.Data.Rows) == 0 {
			footer = "0 rows"
		}
		if g.Data != nil && (len(g.Data.Rows) > h-1 || g.Position() != "" && m.height > 12) {
			footer = g.Position()
		}
		if m.activeTab == TabData && g.Data != nil && len(g.Data.Rows) > 0 && (m.totalRows > PageSize || m.currentPage > 0 || g.Data.Truncated) {
			first := m.currentPage*PageSize + 1
			end := first + len(g.Data.Rows) - 1
			page := fmt.Sprintf("Showing %d–%d of %d rows", first, end, m.totalRows)
			if m.totalRows < end {
				page = fmt.Sprintf("%d–%d", first, end)
				if g.Data.Truncated && !g.Detail() {
					page += "  " + next + " next"
				}
			} else if m.query.Active() || ansi.StringWidth(page) > w-1 {
				page = fmt.Sprintf("%d–%d/%d", first, end, m.totalRows)
			}
			if m.query.Active() {
				footer = page
			} else {
				footer = components.Across(w-1, page, g.Position())
			}
		}
		if m.filter != "" {
			footer = theme.Symbol("× ", "x ") + render.Cell(m.filter) + "   esc clear"
		}
	}
	if !m.loading && m.query.Active() && m.activeTab == TabData {
		footer = m.criteriaFooter(w-1, footer)
	}
	return m.header(marker) + "\n" + components.Surface(m.width, h, t.Bg, body) + "\n" + components.Surface(m.width, 1, t.Bg, " "+components.Muted(footer))
}

// FilterOrders links the two fixed datasets in the read-only demo. Never infer
// a join from arbitrary editor output or run SQL when clicking a result.
func (m *Model) FilterOrders(cities map[string]string, city string) bool {
	if m.Blocked() || m.source == nil || m.tableName != "orders" {
		return false
	}
	m.activeTab = TabData
	if city == m.filter {
		return m.ClearFilter()
	}
	view := *m.source
	view.Rows, view.Nulls = nil, nil
	for i, row := range m.source.Rows {
		if cities[row[0]] != city {
			continue
		}
		view.Rows = append(view.Rows, row)
		if i < len(m.source.Nulls) {
			view.Nulls = append(view.Nulls, m.source.Nulls[i])
		}
	}
	if len(view.Rows) == 0 {
		return false
	}
	m.filter = city
	m.replaceFilteredRows(&view)
	return true
}

func (m *Model) ClearFilter() bool {
	if m.Blocked() || m.filter == "" {
		return false
	}
	m.filter = ""
	m.replaceFilteredRows(m.source)
	return true
}

// The local demo filter replaces rows without going through Begin/Restore.
func (m *Model) replaceFilteredRows(data *db.QueryResult) {
	g := &m.grids[TabData]
	layout := g.Projection()
	_, col := g.Cursor()
	m.replaceRows(data)
	g.SetProjection(layout)
	g.SetCursor(0, col)
}

func (m *Model) replaceRows(data *db.QueryResult) {
	g := grid.New(data)
	m.applyColumns(&g.Grid)
	m.grids[TabData] = g
}

func (m Model) applyColumns(g *render.Grid) {
	index := func(name string) int {
		if name == "" || g.Data == nil {
			return -1
		}
		return slices.Index(g.Data.Columns, name)
	}
	g.SetSort(index(m.query.Sort), m.query.Desc)
	g.Pin(index(m.pinned))
}

func (m Model) DataActive() bool {
	return m.activeTab == TabData && !m.Blocked() && m.source != nil && len(m.source.Columns) > 0
}

func (m *Model) ColumnGrid() *grid.Model {
	if !m.DataActive() {
		return nil
	}
	return &m.grids[TabData]
}

func (m *Model) TogglePin() {
	if !m.DataActive() {
		return
	}
	g := &m.grids[TabData]
	_, c := g.Cursor()
	if g.Pinned() == c {
		c = -1
	}
	m.setPin(c)
}

func (m *Model) setPin(c int) {
	g := &m.grids[TabData]
	g.Pin(c)
	m.pinned = ""
	if g.Pinned() >= 0 {
		m.pinned = g.Data.Columns[c]
	}
}

// ApplyLayout also works when a session opened a different table tab.
// Preserve the source row and select a visible field without revealing a
// hidden one. A nil order resets the projection to the catalog defaults.
func (m *Model) ApplyLayout(order []render.Column, pin, column int) {
	g := &m.grids[TabData]
	if g.Data == nil || len(g.Data.Columns) == 0 {
		return
	}
	if order == nil {
		g.SetProjection(nil)
	} else {
		g.Arrange(order)
	}
	m.setPin(pin)
	if g.ColumnPosition(column) < 0 {
		column = g.StepColumn(m.width-1, 0, -g.ColumnCount())
	}
	row, _ := g.Cursor()
	g.SetCursor(row, column)
}
