package tui

import (
	"context"
	"fmt"

	"charm.land/bubbles/v2/help"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/tui/components/connmanager"
	"github.com/lealencar/lazydb/internal/tui/components/queryeditor"
	"github.com/lealencar/lazydb/internal/tui/components/sidebar"
	"github.com/lealencar/lazydb/internal/tui/components/statusbar"
	"github.com/lealencar/lazydb/internal/tui/components/tableview"
)

// Internal messages for async operations.
type connectedMsg struct {
	pool *pgxpool.Pool
	conn config.Connection
}

type connectErrMsg struct {
	err error
}

type schemasLoadedMsg struct {
	schemas []sidebar.SchemaEntry
}

type schemasErrMsg struct {
	err error
}

type tableDataLoadedMsg struct {
	result    *db.QueryResult
	columns   []db.ColumnInfo
	indexes   []db.IndexInfo
	schema    string
	tableName string
	page      int
}

type totalRowsMsg struct {
	total int
}

type tableDataErrMsg struct {
	err error
}

// panel represents which panel currently has focus.
type panel int

const (
	panelSidebar panel = iota
	panelMain
	panelQuery
)

// Model is the root Bubble Tea model for lazydb.
type Model struct {
	cfg         *config.Config
	pool        *pgxpool.Pool
	keys        KeyMap
	help        help.Model
	activePanel panel
	showHelp    bool
	showQuery   bool

	// Sub-models
	sidebar     sidebar.Model
	tableview   tableview.Model
	queryeditor queryeditor.Model
	connmanager connmanager.Model
	statusbar   statusbar.Model

	width  int
	height int
}

// New creates the root application model.
func New(cfg *config.Config) Model {
	keys := DefaultKeyMap()
	cm := connmanager.New(cfg)
	// Show connection manager on startup if no connections exist
	if len(cfg.Connections) == 0 {
		cm.SetActive(true)
	}

	sb := sidebar.New()
	sb.SetFocused(true)

	return Model{
		cfg:         cfg,
		keys:        keys,
		help:        help.New(),
		activePanel: panelSidebar,
		sidebar:     sb,
		tableview:   tableview.New(),
		queryeditor: queryeditor.New(),
		connmanager: cm,
		statusbar:   statusbar.New(cfg),
	}
}

// Init runs startup commands.
func (m Model) Init() tea.Cmd {
	// If there's already an active connection, connect to it on startup
	if conn := m.cfg.ActiveConnection(); conn != nil && !m.connmanager.Active() {
		return connectCmd(*conn)
	}
	if m.connmanager.Active() {
		return m.connmanager.Init()
	}
	return nil
}

// updateFocus syncs the focused state of sidebar, tableview, and queryeditor with the active panel.
func (m *Model) updateFocus() {
	m.sidebar.SetFocused(m.activePanel == panelSidebar)
	m.tableview.SetFocused(m.activePanel == panelMain)
	m.queryeditor.SetFocused(m.activePanel == panelQuery)
}

// recalcLayout recalculates component sizes based on current state.
func (m *Model) recalcLayout() {
	if m.width == 0 {
		return
	}
	sidebarWidth := m.width / 4
	mainWidth := m.width - sidebarWidth - 1
	queryH := 0
	if m.showQuery {
		queryH = m.height / 3
		if queryH < 10 {
			queryH = 10
		}
	}
	m.sidebar.SetSize(sidebarWidth, m.height-4-queryH)
	m.tableview.SetSize(mainWidth, m.height-4-queryH)
	if m.showQuery {
		m.queryeditor.SetSize(m.width, queryH)
	}
}

// connectCmd returns a command that connects to the database asynchronously.
func connectCmd(conn config.Connection) tea.Cmd {
	return func() tea.Msg {
		ctx := context.Background()
		pool, err := db.Connect(ctx, conn.DSN())
		if err != nil {
			return connectErrMsg{err: err}
		}
		return connectedMsg{pool: pool, conn: conn}
	}
}

// loadSchemasCmd returns a command that loads schemas and tables.
func loadSchemasCmd(pool *pgxpool.Pool) tea.Cmd {
	return func() tea.Msg {
		ctx := context.Background()
		schemaNames, err := db.ListSchemas(ctx, pool)
		if err != nil {
			return schemasErrMsg{err: err}
		}

		var entries []sidebar.SchemaEntry
		for _, s := range schemaNames {
			tables, err := db.ListTables(ctx, pool, s)
			if err != nil {
				return schemasErrMsg{err: err}
			}
			entries = append(entries, sidebar.SchemaEntry{
				Name:   s,
				Tables: tables,
			})
		}
		return schemasLoadedMsg{schemas: entries}
	}
}

// loadTableCmd fetches data, structure, and indexes for a table at a given page.
func loadTableCmd(pool *pgxpool.Pool, schema, tableName string, page int) tea.Cmd {
	return func() tea.Msg {
		ctx := context.Background()

		offset := page * tableview.PageSize
		query := fmt.Sprintf(
			`SELECT * FROM "%s"."%s" LIMIT %d OFFSET %d`,
			schema, tableName, tableview.PageSize, offset,
		)
		result, err := db.ExecuteQuery(ctx, pool, query)
		if err != nil {
			return tableDataErrMsg{err: err}
		}

		columns, err := db.DescribeTable(ctx, pool, schema, tableName)
		if err != nil {
			return tableDataErrMsg{err: err}
		}

		indexes, err := db.ListIndexes(ctx, pool, schema, tableName)
		if err != nil {
			return tableDataErrMsg{err: err}
		}

		return tableDataLoadedMsg{
			result:    result,
			columns:   columns,
			indexes:   indexes,
			schema:    schema,
			tableName: tableName,
			page:      page,
		}
	}
}

// countRowsCmd returns the total row count for a table.
func countRowsCmd(pool *pgxpool.Pool, schema, tableName string) tea.Cmd {
	return func() tea.Msg {
		ctx := context.Background()
		count, err := db.CountRows(ctx, pool, schema, tableName)
		if err != nil {
			return tableDataErrMsg{err: err}
		}
		return totalRowsMsg{total: count}
	}
}

// executeUserQueryCmd runs an arbitrary SQL query asynchronously.
func executeUserQueryCmd(pool *pgxpool.Pool, query string) tea.Cmd {
	return func() tea.Msg {
		ctx := context.Background()
		result, err := db.ExecuteQuery(ctx, pool, query)
		if err != nil {
			return queryeditor.QueryErrMsg{Err: err, Query: query}
		}
		return queryeditor.QueryResultMsg{Result: result, Query: query}
	}
}

// Update handles incoming messages and updates state.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m.connmanager.SetSize(msg.Width, msg.Height)
		sidebarWidth := msg.Width / 4
		mainWidth := msg.Width - sidebarWidth - 1
		queryH := 0
		if m.showQuery {
			queryH = msg.Height / 3
			if queryH < 10 {
				queryH = 10
			}
		}
		m.sidebar.SetSize(sidebarWidth, msg.Height-4-queryH)
		m.tableview.SetSize(mainWidth, msg.Height-4-queryH)
		if m.showQuery {
			m.queryeditor.SetSize(msg.Width, queryH)
		}
		return m, nil

	case connmanager.ConnectionSavedMsg:
		m.statusbar.SetStatus("connecting...")
		return m, connectCmd(msg.Conn)

	case connmanager.ConnectionSelectedMsg:
		m.statusbar.SetStatus("connecting...")
		return m, connectCmd(msg.Conn)

	case connmanager.CancelledMsg:
		return m, nil

	case connectedMsg:
		if m.pool != nil {
			m.pool.Close()
		}
		m.pool = msg.pool
		m.statusbar.SetStatus(fmt.Sprintf("connected: %s @ %s", msg.conn.Database, msg.conn.Host))
		return m, loadSchemasCmd(m.pool)

	case connectErrMsg:
		m.statusbar.SetStatus("error: " + msg.err.Error())
		return m, nil

	case schemasLoadedMsg:
		m.sidebar.SetSchemas(msg.schemas)
		return m, nil

	case schemasErrMsg:
		m.statusbar.SetStatus("schema error: " + msg.err.Error())
		return m, nil

	case sidebar.TableSelectedMsg:
		if m.pool == nil {
			m.statusbar.SetStatus("not connected")
			return m, nil
		}
		m.tableview.SetLoading(msg.Schema, msg.Table)
		m.statusbar.SetStatus(fmt.Sprintf("loading %s.%s...", msg.Schema, msg.Table))
		return m, tea.Batch(
			loadTableCmd(m.pool, msg.Schema, msg.Table, 0),
			countRowsCmd(m.pool, msg.Schema, msg.Table),
			m.tableview.Init(),
		)

	case tableview.RequestPageMsg:
		if m.pool == nil {
			return m, nil
		}
		m.tableview.SetLoading(msg.Schema, msg.Table)
		m.statusbar.SetStatus(fmt.Sprintf("loading page %d...", msg.Page+1))
		return m, tea.Batch(
			loadTableCmd(m.pool, msg.Schema, msg.Table, msg.Page),
			m.tableview.Init(),
		)

	case tableview.RefreshMsg:
		if m.pool == nil {
			return m, nil
		}
		m.tableview.SetLoading(msg.Schema, msg.Table)
		m.statusbar.SetStatus(fmt.Sprintf("refreshing %s.%s...", msg.Schema, msg.Table))
		return m, tea.Batch(
			loadTableCmd(m.pool, msg.Schema, msg.Table, m.tableview.CurrentPage()),
			countRowsCmd(m.pool, msg.Schema, msg.Table),
			m.tableview.Init(),
		)

	case tableview.CopiedMsg:
		m.statusbar.SetStatus("copied to clipboard")
		return m, nil

	case tableview.CopyErrMsg:
		m.statusbar.SetStatus("copy failed: " + msg.Err.Error())
		return m, nil

	case tableDataLoadedMsg:
		m.tableview.SetData(msg.result)
		m.tableview.SetStructure(msg.columns)
		m.tableview.SetIndexes(msg.indexes)
		m.tableview.SetPage(msg.page)
		m.statusbar.SetStatus(fmt.Sprintf("%s.%s  (%d rows)", msg.schema, msg.tableName, len(msg.result.Rows)))
		return m, nil

	case totalRowsMsg:
		m.tableview.SetTotalRows(msg.total)
		return m, nil

	case tableDataErrMsg:
		m.tableview.SetError(msg.err.Error())
		m.statusbar.SetStatus("error: " + msg.err.Error())
		return m, nil

	case queryeditor.ExecuteQueryMsg:
		if m.pool == nil {
			m.statusbar.SetStatus("not connected")
			return m, nil
		}
		m.statusbar.SetStatus("executing query...")
		return m, executeUserQueryCmd(m.pool, msg.Query)

	case queryeditor.QueryResultMsg:
		m.statusbar.SetStatus(fmt.Sprintf("query OK — %d rows", len(msg.Result.Rows)))
		var cmd tea.Cmd
		m.queryeditor, cmd = m.queryeditor.Update(msg)
		return m, cmd

	case queryeditor.QueryErrMsg:
		m.statusbar.SetStatus("query error: " + msg.Err.Error())
		var cmd tea.Cmd
		m.queryeditor, cmd = m.queryeditor.Update(msg)
		return m, cmd
	}

	// If connection manager is active, delegate all input to it
	if m.connmanager.Active() {
		var cmd tea.Cmd
		m.connmanager, cmd = m.connmanager.Update(msg)
		return m, cmd
	}

	switch msg := msg.(type) {
	case tea.KeyMsg:
		switch {
		case msg.String() == "ctrl+c":
			return m, tea.Quit

		case msg.String() == "q":
			// Don't quit if the query editor is focused (user may be typing)
			if m.activePanel == panelQuery {
				break
			}
			return m, tea.Quit

		case msg.String() == "esc":
			if m.showQuery && m.activePanel == panelQuery {
				m.showQuery = false
				m.activePanel = panelSidebar
				m.updateFocus()
				m.recalcLayout()
				return m, nil
			}

		case msg.String() == "c":
			m.connmanager.SetActive(true)
			m.connmanager.SetSize(m.width, m.height)
			return m, m.connmanager.Init()

		case msg.String() == "tab":
			panelCount := panel(2)
			if m.showQuery {
				panelCount = 3
			}
			m.activePanel = (m.activePanel + 1) % panelCount
			m.updateFocus()
			return m, nil

		case msg.String() == "shift+tab":
			panelCount := panel(2)
			if m.showQuery {
				panelCount = 3
			}
			m.activePanel = (m.activePanel - 1 + panelCount) % panelCount
			m.updateFocus()
			return m, nil

		case msg.String() == "?":
			m.showHelp = !m.showHelp
			return m, nil

		case msg.String() == ":":
			m.showQuery = !m.showQuery
			if m.showQuery {
				m.activePanel = panelQuery
			} else {
				m.activePanel = panelSidebar
			}
			m.updateFocus()
			// Recalculate sizes when toggling query editor
			m.recalcLayout()
			if m.showQuery {
				return m, m.queryeditor.Init()
			}
			return m, nil
		}
	}

	// Delegate to the focused panel
	var cmd tea.Cmd
	switch m.activePanel {
	case panelSidebar:
		m.sidebar, cmd = m.sidebar.Update(msg)
	case panelMain:
		m.tableview, cmd = m.tableview.Update(msg)
	case panelQuery:
		m.queryeditor, cmd = m.queryeditor.Update(msg)
	}

	return m, cmd
}

// View renders the full terminal UI.
func (m Model) View() tea.View {
	v := tea.View{AltScreen: true}

	if m.width == 0 {
		v.Content = "Loading…"
		return v
	}

	// Show connection manager overlay when active
	if m.connmanager.Active() {
		v.Content = m.connmanager.View()
		return v
	}

	sidebarView := m.sidebar.View()
	mainView := m.tableview.View()

	top := lipglossRow(sidebarView, mainView, m.width)

	helpView := m.help.ShortHelpView(m.keys.ShortHelp())
	status := m.statusbar.View(m.width)

	sections := []string{top, status, helpView}
	if m.showQuery {
		sections = []string{top, m.queryeditor.View(), status, helpView}
	}

	v.Content = joinVertical(sections...)
	return v
}

func lipglossRow(left, right string, totalWidth int) string {
	return lipgloss.JoinHorizontal(lipgloss.Top, left, right)
}

func joinVertical(parts ...string) string {
	result := ""
	for _, p := range parts {
		result += p + "\n"
	}
	return result
}
