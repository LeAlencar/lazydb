package tui

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/harmonica"
	"github.com/charmbracelet/x/ansi"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/theme"
	"github.com/lealencar/lazydb/internal/tui/components/connmanager"
	"github.com/lealencar/lazydb/internal/tui/components/queryeditor"
	"github.com/lealencar/lazydb/internal/tui/components/sidebar"
	"github.com/lealencar/lazydb/internal/tui/components/statusbar"
	"github.com/lealencar/lazydb/internal/tui/components/tableview"
)

type panel int

const (
	panelSidebar panel = iota
	panelMain
	panelQuery
)

type animTickMsg struct{}

type Model struct {
	dsn                                                     string
	pool                                                    *pgxpool.Pool
	session, selection                                      context.Context
	cancelSession, cancelSelection, cancelPage, cancelQuery context.CancelFunc

	activePanel                    panel
	showHelp, showQuery, fullQuery bool
	helpOffset                     int
	sidebar                        sidebar.Model
	tableview                      tableview.Model
	queryeditor                    queryeditor.Model
	connmanager                    connmanager.Model
	statusbar                      statusbar.Model
	width, height                  int
	querySpring                    harmonica.Spring
	queryHeight, queryVelocity     float64
	animating                      bool
}

func New(cfg *config.Config) Model { return NewWithDSN(cfg, "") }

// NewWithDSN opens an optional one-off connection without persisting it.
func NewWithDSN(cfg *config.Config, dsn string) Model {
	if conn := cfg.ActiveConnection(); dsn == "" && conn != nil {
		dsn = conn.DSN()
	}
	m := Model{dsn: dsn, sidebar: sidebar.New(), tableview: tableview.New(), queryeditor: queryeditor.New(),
		connmanager: connmanager.New(cfg), statusbar: statusbar.New(),
		querySpring: harmonica.NewSpring(harmonica.FPS(60), 24, 1)}
	m.session, m.cancelSession = context.WithCancel(context.Background())
	m.connmanager.SetActive(dsn == "")
	if dsn != "" {
		m.statusbar.SetStatus("connecting…")
	}
	m.focus(panelSidebar)
	return m
}

func (m Model) Close() {
	m.cancelSession()
	if m.pool != nil {
		m.pool.Close()
	}
}

func (m Model) Init() tea.Cmd {
	if m.dsn != "" {
		return connectCmd(m.session, m.dsn)
	}
	return m.connmanager.Init()
}

func (m *Model) reconnect(conn config.Connection) tea.Cmd {
	m.Close()
	m.session, m.cancelSession = context.WithCancel(context.Background())
	m.pool, m.cancelSelection, m.cancelPage, m.cancelQuery = nil, nil, nil, nil
	m.dsn = conn.DSN()
	m.sidebar, m.tableview, m.queryeditor = sidebar.New(), tableview.New(), queryeditor.New()
	m.statusbar = statusbar.New()
	m.statusbar.SetStatus("connecting…")
	m.showQuery, m.fullQuery = false, false
	m.focus(panelSidebar)
	m.snapLayout()
	return connectCmd(m.session, m.dsn)
}

func (m *Model) focus(p panel) {
	m.activePanel = p
	m.sidebar.SetFocused(p == panelSidebar)
	m.tableview.SetFocused(p == panelMain)
	m.queryeditor.SetFocused(p == panelQuery)
}

func (m Model) queryTarget() float64 {
	if !m.showQuery {
		return 0
	}
	if m.fullQuery || m.height < 21 {
		if m.activePanel != panelQuery {
			return 0
		}
		return float64(max(0, m.height-2))
	}
	return float64(max(12, (m.height-2)*60/100))
}

func (m *Model) snapLayout() {
	m.queryHeight, m.queryVelocity, m.animating = m.queryTarget(), 0, false
	m.layout()
}

func (m Model) panelHeights() (int, int) {
	h := max(0, m.height-2)
	q := min(h, max(0, int(math.Round(m.queryHeight))))
	if q < 3 {
		q = 0
	}
	if h-q < 6 {
		q = h
	}
	return h - q, q
}

func (m *Model) layout() {
	top, q := m.panelHeights()
	left := min(38, max(20, m.width/4))
	right := m.width - left
	if m.width < 68 {
		left, right = m.width, m.width
	}
	m.sidebar.SetSize(left, top)
	m.tableview.SetSize(right, top)
	if q > 0 {
		m.queryeditor.SetSize(m.width, q)
	}
}

func animTick() tea.Cmd {
	return tea.Tick(time.Second/60, func(time.Time) tea.Msg { return animTickMsg{} })
}

func (m *Model) toggleQuery() tea.Cmd {
	m.showQuery = !m.showQuery
	if m.showQuery {
		m.focus(panelQuery)
	} else {
		m.focus(panelSidebar)
	}
	if m.height < 21 || m.fullQuery {
		m.snapLayout()
		return nil
	}
	if m.animating {
		return nil
	}
	m.animating = true
	return animTick()
}

func (m *Model) loadTable(schema, table string, page int, recount bool) tea.Cmd {
	if m.pool == nil {
		m.statusbar.SetStatus("not connected")
		return nil
	}
	var count tea.Cmd
	if recount || m.selection == nil {
		if m.cancelSelection != nil {
			m.cancelSelection()
		}
		m.selection, m.cancelSelection = context.WithCancel(m.session)
		count = countRowsCmd(m.selection, m.pool, schema, table)
	}
	if m.cancelPage != nil {
		m.cancelPage()
	}
	ctx, cancel := context.WithCancel(m.selection)
	m.cancelPage = cancel
	m.tableview.SetLoading(schema, table)
	m.statusbar.SetStatus(fmt.Sprintf("loading %s.%s…", schema, table))
	return tea.Batch(loadTableCmd(ctx, m.pool, schema, table, page), count, m.tableview.Init())
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if r, ok := msg.(response); ok {
		if r.owner.Err() != nil {
			if conn, ok := r.msg.(connectionMsg); ok && conn.pool != nil {
				conn.pool.Close()
			}
			return m, nil
		}
		msg = r.msg
	}
	var cmd tea.Cmd
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.connmanager.SetSize(m.width, m.height)
		m.snapLayout()
	case animTickMsg:
		if !m.animating {
			return m, nil
		}
		target := m.queryTarget()
		m.queryHeight, m.queryVelocity = m.querySpring.Update(m.queryHeight, m.queryVelocity, target)
		if math.Abs(m.queryHeight-target) < 0.1 {
			m.snapLayout()
		} else {
			m.layout()
			cmd = animTick()
		}
	case spinner.TickMsg:
		var a, b tea.Cmd
		m.sidebar, a = m.sidebar.Update(msg)
		m.tableview, b = m.tableview.Update(msg)
		m.queryeditor, cmd = m.queryeditor.Update(msg)
		cmd = tea.Batch(a, b, cmd)
	case connmanager.ConnectionSavedMsg:
		cmd = m.reconnect(msg.Conn)
	case connmanager.ConnectionSelectedMsg:
		cmd = m.reconnect(msg.Conn)
	case connmanager.CancelledMsg:
		return m, nil
	case connectionMsg:
		if msg.err != nil {
			m.tableview.SetError(msg.err.Error())
			m.statusbar.SetStatus("connection failed · c to retry")
			return m, nil
		}
		m.pool = msg.pool
		cfg := m.pool.Config().ConnConfig
		m.statusbar.SetConnection(cfg.Database, cfg.Host, msg.latency)
		m.statusbar.SetStatus("loading schema…")
		cmd = tea.Batch(loadSchemasCmd(m.session, m.pool), m.sidebar.StartLoading())
	case schemasMsg:
		m.sidebar.SetSchemas(msg.entries)
		if msg.err != nil {
			m.tableview.SetError(msg.err.Error())
			m.statusbar.SetStatus("schema error")
		} else {
			m.statusbar.SetStatus("ready")
		}
	case sidebar.TableSelectedMsg:
		m.focus(panelMain)
		cmd = m.loadTable(msg.Schema, msg.Table, 0, true)
	case tableview.RequestPageMsg:
		cmd = m.loadTable(msg.Schema, msg.Table, msg.Page, false)
	case tableview.RefreshMsg:
		cmd = m.loadTable(msg.Schema, msg.Table, m.tableview.CurrentPage(), true)
	case tableview.CopiedMsg:
		m.statusbar.SetStatus("copied to clipboard")
	case tableview.CopyErrMsg:
		m.statusbar.SetStatus("copy failed: " + msg.Err.Error())
	case tableMsg:
		if msg.err != nil {
			m.tableview.SetError(msg.err.Error())
			m.statusbar.SetStatus("table error")
			return m, nil
		}
		m.tableview.SetData(msg.result)
		m.tableview.SetStructure(msg.columns)
		m.tableview.SetIndexes(msg.indexes)
		m.tableview.SetPage(msg.page)
		m.statusbar.SetStatus(m.tableview.Schema() + "." + m.tableview.TableName())
	case totalRowsMsg:
		if msg.err == nil {
			m.tableview.SetTotalRows(msg.total)
		}
	case queryeditor.ExecuteQueryMsg:
		if m.pool == nil {
			m.statusbar.SetStatus("not connected")
			m.queryeditor, cmd = m.queryeditor.Update(queryeditor.QueryErrMsg{Err: errors.New("Not connected. Press Esc, then c to connect.")})
			return m, cmd
		}
		ctx, cancel := context.WithCancel(m.session)
		m.cancelQuery = cancel
		m.statusbar.SetStatus("running · ctrl+x cancel")
		cmd = tea.Batch(executeUserQueryCmd(ctx, m.pool, msg.Query), m.queryeditor.Init())
	case queryMsg:
		if m.cancelQuery != nil {
			m.cancelQuery()
			m.cancelQuery = nil
		}
		if msg.err != nil {
			m.statusbar.SetStatus("query failed")
			m.queryeditor, cmd = m.queryeditor.Update(queryeditor.QueryErrMsg{Err: msg.err, Query: msg.query})
		} else {
			m.statusbar.SetStatus(msg.result.Summary())
			m.queryeditor, cmd = m.queryeditor.Update(queryeditor.QueryResultMsg{Result: msg.result, Query: msg.query})
		}
		m.statusbar.SetExecDuration(msg.duration)
	default:
		cmd = m.input(msg)
	}
	return m, cmd
}

func (m *Model) input(msg tea.Msg) tea.Cmd {
	var cmd tea.Cmd
	press, isKey := msg.(tea.KeyPressMsg)
	k := press.String()
	if isKey && k == "ctrl+c" {
		return tea.Quit
	}
	if m.connmanager.Active() {
		m.connmanager, cmd = m.connmanager.Update(msg)
		return cmd
	}
	if m.showHelp {
		if isKey {
			switch k {
			case "?", "f1", "esc", "q":
				m.showHelp = false
			case "j", "down":
				m.helpOffset = min(m.helpOffset+1, m.maxHelpOffset())
			case "k", "up":
				m.helpOffset = max(0, m.helpOffset-1)
			}
		}
		return nil
	}
	if isKey && k == "ctrl+x" && m.cancelQuery != nil {
		m.cancelQuery()
		m.cancelQuery = nil
		m.statusbar.SetStatus("query cancelled")
		m.queryeditor, cmd = m.queryeditor.Update(queryeditor.QueryErrMsg{Err: errors.New("Query cancelled")})
		return cmd
	}
	typing := m.activePanel == panelQuery || m.sidebar.Filtering()
	if isKey && (k == "f1" || (k == "?" && !typing)) {
		m.showHelp, m.helpOffset = true, 0
		return nil
	}
	if isKey && !m.sidebar.Filtering() {
		switch k {
		case "tab", "shift+tab":
			count := panel(2)
			if m.showQuery {
				count++
			}
			direction := panel(1)
			if k == "shift+tab" {
				direction = -1
			}
			m.focus((m.activePanel + count + direction) % count)
			m.snapLayout()
			return nil
		case "esc":
			if m.activePanel == panelQuery && !m.queryeditor.Browsing() {
				return m.toggleQuery()
			}
			if m.activePanel == panelMain {
				m.focus(panelSidebar)
				return nil
			}
		case "ctrl+f":
			if m.activePanel == panelQuery {
				m.fullQuery = !m.fullQuery
				m.snapLayout()
				return nil
			}
		}
		if !typing {
			switch k {
			case "q":
				return tea.Quit
			case "t":
				theme.Toggle()
				return nil
			case "c":
				m.connmanager.SetActive(true)
				m.connmanager.AllowCancel()
				m.connmanager.SetSize(m.width, m.height)
				return m.connmanager.Init()
			case ":":
				if m.showQuery {
					m.focus(panelQuery)
					m.snapLayout()
					return nil
				}
				return m.toggleQuery()
			case "r":
				if m.activePanel == panelSidebar && m.pool != nil {
					return tea.Batch(loadSchemasCmd(m.session, m.pool), m.sidebar.StartLoading())
				}
			}
		}
	}
	switch m.activePanel {
	case panelSidebar:
		m.sidebar, cmd = m.sidebar.Update(msg)
	case panelMain:
		m.tableview, cmd = m.tableview.Update(msg)
	case panelQuery:
		m.queryeditor, cmd = m.queryeditor.Update(msg)
	}
	return cmd
}

func (m Model) View() tea.View {
	v := tea.View{AltScreen: true}
	switch {
	case m.width <= 0 || m.height <= 0:
		return v
	case m.width < 32 || m.height < 12:
		v.Content = ansi.Truncate("Resize to at least 32 × 12", m.width, "…")
	case m.connmanager.Active():
		v.Content = m.connmanager.View()
	case m.showHelp:
		v.Content = m.helpView()
	default:
		var parts []string
		top, q := m.panelHeights()
		if top > 0 {
			switch {
			case m.width >= 68:
				parts = append(parts, lipgloss.JoinHorizontal(lipgloss.Top, m.sidebar.View(), m.tableview.View()))
			case m.activePanel == panelMain:
				parts = append(parts, m.tableview.View())
			default:
				parts = append(parts, m.sidebar.View())
			}
		}
		if q > 0 {
			parts = append(parts, m.queryeditor.View())
		}
		parts = append(parts, m.statusbar.View(m.width), m.shortHelp())
		v.Content = strings.Join(parts, "\n")
	}
	return v
}
