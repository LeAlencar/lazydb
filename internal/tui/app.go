package tui

import (
	"context"
	"math"
	"os"
	"strings"
	"sync"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/harmonica"
	"github.com/charmbracelet/x/ansi"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/history"
	"github.com/lealencar/lazydb/internal/sshtunnel"
	"github.com/lealencar/lazydb/internal/theme"
	"github.com/lealencar/lazydb/internal/tui/components"
	"github.com/lealencar/lazydb/internal/tui/components/cellview"
	"github.com/lealencar/lazydb/internal/tui/components/connmanager"
	"github.com/lealencar/lazydb/internal/tui/components/jsonview"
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

// Model owns the terminal. Each workspace owns a separate connection, SQL buffers,
// outstanding database requests and navigation history.
type Model struct {
	cfg                 *config.Config
	deliveries          deliveryHistory
	open                openBackend
	sessionPath         string
	paneLayouts         map[string][]paneLayout
	openedProfile       bool
	keyLabel, keyAction map[string]string
	vimEnabled          bool
	motion              gridMotion
	*workspace
	tabs                        []*workspace
	current                     int
	connmanager                 connmanager.Model
	home                        *homeScreen
	inbox                       agentInbox
	clients                     *clientManager
	health                      healthSession
	themeEditor                 *themeEditor
	appearanceProfile           string
	sessionPalette              theme.Name
	palette                     palettePreferences
	lightBackground             bool
	width, height               int
	showHelp, manualTheme       bool
	helpOffset                  int
	spring                      harmonica.Spring
	reducedMotion, mouseEnabled bool
	sidebarWidth                int
	relatedPreview              bool
	prefix, confirming          bool
	drag                        divider
	editor                      *externalEditor
	quitPrompt                  *dialog
}

type workspace struct {
	tabActivity
	cancelConnect                  context.CancelFunc
	demoStartup                    bool
	picker                         *switcher
	ssh                            *sshtunnel.Config
	production, skipCount, keyring bool
	queries                        history.Store
	favorites                      objectFavorites
	dialog                         *dialog
	reportWrite                    sync.Mutex
	pendingEdit                    *db.CellEdit
	tree                           *jsonview.Model
	cell                           *cellview.Model
	preview                        previewRequest
	columns                        *columnPicker
	comparison                     *resultComparison
	environments                   *environmentReview
	filter                         *columnFilter
	demoCities                     map[string]string
	*sqlBuffer
	buffers                                    []*sqlBuffer
	split                                      sqlSplit
	bufferNumber                               int
	sqlTarget                                  string
	jump                                       objectFocus
	profileName, clientName                    string
	restoreTable                               *savedTable
	dsn                                        string
	secretProfile                              *config.Connection
	secretID                                   string
	secretProblem                              secretProblem
	restoreSecret                              *savedTab
	pool                                       db.Backend
	catalog                                    *db.CatalogCache
	catalogCtx                                 context.Context
	cancelCatalog                              context.CancelFunc
	session, selection                         context.Context
	cancelSession, cancelSelection, cancelPage context.CancelFunc
	activePanel                                panel
	showQuery, fullQuery, hideExplorer         bool
	zoomed                                     bool
	sidebar                                    sidebar.Model
	tableview                                  tableview.Model
	statusbar                                  statusbar.Model
	back                                       []location
	locationBack                               *locationFocus
	recordMove                                 *recordMove
	reveal                                     *panelReveal
	expansion                                  *recordReveal
	progress                                   *progressCue
	customWidth, customHeight                  int
	panes                                      paneSettings
	explorerWidth, explorerVelocity            float64
	queryHeight, queryVelocity                 float64
	animating                                  bool
}

func New(cfg *config.Config) Model {
	// A remembered index (including an omitted index decoding to zero)
	// is not an explicit choice of client. --conn uses NewWithDSN.
	active := cfg.ActiveConnection()
	if !cfg.Home && !cfg.Session.Enabled && (active == nil || cfg.ClientForProfile(active.Name) == "") {
		return NewWithDSN(cfg, "")
	}
	m := newModel(cfg)
	m.addWorkspace("")
	if cfg.Session.Enabled {
		m.offerSession()
	} else {
		m.connmanager.SetActive(true)
	}
	if cfg.Home && m.dialog == nil {
		m.showHome()
	}
	return m
}

func newModel(cfg *config.Config) Model {
	a := cfg.SelectedAppearance()
	m := Model{cfg: cfg, open: db.OpenWithSSH, relatedPreview: a.RelatedPreview == nil || *a.RelatedPreview, manualTheme: theme.Configure(a), sidebarWidth: a.SidebarWidth, connmanager: connmanager.New(cfg),
		appearanceProfile: cfg.AppearanceProfile,
		spring:            harmonica.NewSpring(motionStep.Seconds(), 49, 1),
		reducedMotion:     staticMotion(a),
		mouseEnabled:      (a.Mouse == nil || *a.Mouse) && os.Getenv("LAZYDB_MOUSE") != "0"}
	if cfg.RememberPalette {
		m.palette = loadPalettePreferences()
	}
	m.vimEnabled = cfg.VimNavigation
	m.configureKeys()
	return m
}

// NewWithDSN opens an optional one-off connection without persisting it.
func NewWithDSN(cfg *config.Config, dsn string) Model {
	var profile *config.Connection
	var err error
	if dsn == "" {
		profile = cfg.ActiveConnection()
		if profile != nil {
			dsn, err = browserDSN(*profile)
		}
	}
	m := newModel(cfg)
	ready := err == nil && (dsn != "" || profile != nil && profile.HasSecretRef())
	m.connmanager.SetActive(!ready)
	if err != nil {
		m.connmanager.SetError(err.Error())
	}
	if profile != nil && ready {
		m.addWorkspaceFor(dsn, profile.SSH, profile)
	} else {
		m.addWorkspace(dsn)
	}
	return m
}

func (m Model) Init() tea.Cmd {
	if m.hasTarget() {
		return tea.Batch(tea.RequestBackgroundColor, bind(m.workspace, m.connectCmd()))
	}
	return tea.Batch(tea.RequestBackgroundColor, m.connmanager.Init(), m.loadHomeOverview())
}

func (m *Model) startBrowser() {
	m.focus(panelSidebar)
	if m.dsn == db.DemoDSN && m.clientName == "" {
		m.demoStartup = true
		m.focus(panelMain)
		m.showQuery = true
		m.queryeditor.SetQuery(db.DemoQuery)
		m.clean = db.DemoQuery
	}
}

func (m *Model) focus(p panel) {
	if p != m.activePanel {
		m.locationBack = nil
		m.zoomed = false
	}
	m.activePanel = p
	if p == panelSidebar {
		m.hideExplorer = false
	} else {
		m.sidebar.StopFilter()
	}
	m.sidebar.SetFocused(p == panelSidebar)
	m.tableview.SetFocused(p == panelMain)
	m.queryeditor.SetFocused(p == panelQuery)
}

func (m Model) queryTarget() float64 {
	if !m.showQuery || m.zoomed {
		return 0
	}
	if m.fullQuery || m.queryeditor.FocusMode() || m.height < 21 {
		if m.activePanel != panelQuery {
			return 0
		}
		return float64(max(0, m.height-2))
	}
	if height := paneSize(m.customHeight, m.height-2, m.panes.SQL); height > 0 {
		return float64(min(m.height-8, max(9, height)))
	}
	return float64(max(12, (m.height-2)*55/100))
}

func (m Model) explorerTarget() float64 {
	if m.zoomed || m.hideExplorer || m.width < 68 || m.queryeditor.FocusMode() || (m.showQuery && m.activePanel == panelQuery && (m.fullQuery || m.height < 21)) {
		return 0
	}
	if width := paneSize(m.customWidth, m.width, m.panes.Explorer); width > 0 {
		return float64(min(m.width-34, max(16, width)))
	}
	w := min(36, max(18, m.width/4))
	if m.sidebarWidth > 0 {
		w = min(m.width-34, m.sidebarWidth)
	}
	return float64(w)
}

func (m Model) leftWidth() int {
	w := int(math.Round(m.explorerWidth))
	if w < 5 {
		return 0
	}
	return w
}

func (m *Model) snapLayout() {
	m.stopPanel()
	m.explorerWidth, m.explorerVelocity = m.explorerTarget(), 0
	m.queryHeight, m.queryVelocity = m.queryTarget(), 0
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

func (m Model) inspectorHeight() int {
	if m.width < 68 || m.leftWidth() < 16 || m.height < 18 || m.zoomed || m.panes.HideInspector {
		return 0
	}
	g, _ := m.tableview.Record()
	if g.Data == nil || len(g.Data.Rows) == 0 {
		return 0
	}
	return min(20, (m.height-2)*7/10)
}

func (m *Model) layout() {
	top, q := m.panelHeights()
	if m.queryeditor.FocusMode() {
		// Resizing hidden viewports can clamp their scroll offsets.
		m.layoutSQL(m.width, q)
		return
	}
	left := m.leftWidth()
	right := m.width - left
	if m.width < 68 || (m.zoomed && m.activePanel == panelSidebar) {
		left, right = m.width, m.width
	}
	sideHeight := top
	if m.width >= 68 && !m.zoomed {
		sideHeight = top + q - m.inspectorHeight()
	}
	m.sidebar.SetSize(left, sideHeight)
	m.tableview.SetSize(right, top)
	if q > 0 {
		m.layoutSQL(right, q)
	}
}

func (m *Model) toggleQuery() tea.Cmd {
	m.showQuery = !m.showQuery
	if m.showQuery {
		m.focus(panelQuery)
	} else {
		m.focus(panelSidebar)
	}
	return m.transition()
}

func (m *Model) loadTable(schema, table string, page int, recount bool) tea.Cmd {
	return m.loadView(schema, table, m.tableview.PageBookmark(page), recount)
}

func (m *Model) loadView(schema, table string, view tableview.Bookmark, recount bool) tea.Cmd {
	if m.picker != nil && m.picker.relationships != nil && (schema != m.tableview.Schema() || table != m.tableview.TableName()) {
		m.closePicker()
	}
	m.locationBack = nil
	m.restoreTable = nil
	m.jump = objectFocus{}
	if m.pool == nil {
		m.statusbar.SetStatus("not connected")
		return nil
	}
	catalog := m.metadata()
	var count, metadata tea.Cmd
	if recount || m.selection == nil {
		if m.cancelSelection != nil {
			m.cancelSelection()
		}
		m.startSelection()
		m.tableview.StartMetadata()
		metadata = loadMetadataCmd(m.selection, catalog, schema, table)
		if !m.skipCount {
			count = countRowsCmd(m.selection, m.pool, schema, table, view.Query)
		}
	}
	m.finishPage()
	ctx, cancel := context.WithCancel(m.selection)
	m.cancelPage = cancel
	m.beginTableLoad(metadata != nil, count != nil)
	m.tableview.SetLoading(schema, table)
	m.tableview.Begin(view, recount)
	m.layout()
	if m.cancelQuery == nil {
		m.statusbar.SetStatus("")
	}
	page, delay := loadTableCmds(ctx, catalog, schema, table, view, m.dsn == db.DemoDSN)
	return tea.Batch(page, metadata, count, delay)
}

func (m *Model) process(msg tea.Msg) tea.Cmd {
	if r, ok := msg.(response); ok {
		if r.owner.Err() != nil {
			return nil
		}
		msg = r.msg
	}
	var cmd tea.Cmd
	switch msg := msg.(type) {
	case tea.BackgroundColorMsg:
		if msg.Color != nil {
			m.lightBackground = !msg.IsDark()
		}
		if !m.manualTheme && msg.Color != nil && msg.IsDark() != (theme.Active.Name == theme.Dark) {
			theme.Toggle()
			m.restyle()
		}
	case tea.WindowSizeMsg:
		m.drag = noDivider
		if m.split.other != nil {
			m.invalidateCommands()
		}
		m.width, m.height = msg.Width, msg.Height
		m.connmanager.SetSize(m.width, m.height)
		m.snapLayout()
	case *panelReveal, *recordReveal, *progressCue:
		return m.motionTick(msg)
	case *recordMove:
		if m.recordMove == msg {
			return m.advanceRecordMove(msg)
		}
	case connmanager.ConnectionSavedMsg:
		cmd = m.openProfile(msg.Conn)
	case connmanager.ConnectionSelectedMsg:
		cmd = m.openProfile(msg.Conn)
	case connmanager.DemoMsg:
		cmd = m.openConnection(db.DemoDSN, nil)
	case connmanager.CancelledMsg:
		return nil
	case environmentReply:
		m.receiveEnvironment(msg)
	case connectionMsg:
		m.closeEnvironment()
		m.finishConnect(msg)
		m.finishWork(connectionWork, msg.err != nil)
		if msg.err != nil {
			if m.secretProfile != nil {
				m.secretProblem = secretConnectionProblem(msg.err)
				m.tableview.SetError(m.secretProblem.Error())
				if m.dialog == nil && m.picker == nil && !m.prefix && !m.confirming {
					m.showSecretGuide()
				}
			} else if m.keyring && m.ssh == nil {
				m.tableview.SetError("Cannot open saved database connection")
			} else {
				m.tableview.SetError(msg.err.Error())
			}
			m.layout()
			m.statusbar.SetStatus("connect failed")
			return nil
		}
		m.invalidateReport()
		m.discardCatalog()
		if m.pool != nil {
			m.tableview = tableview.New()
			m.tableview.SetFocused(m.activePanel == panelMain)
			m.sidebar.SetSchemas(nil)
			m.back = nil
			m.layout()
		}
		if m.secretProfile != nil {
			m.secretID = msg.secretID
			m.inheritGuards(m.workspace)
			m.initHistory(m.cfg)
			if tab := m.restoreSecret; tab != nil {
				m.restoreSecret = nil
				if len(m.buffers) == 1 && m.number == 1 && m.queryeditor.SQL() == "" {
					m.resumeTab(*tab)
				}
			}
		}
		m.pool = msg.pool
		driver := m.engineName()
		m.statusbar.SetConnection(driver+"  ·  "+m.pool.Database(), m.pool.Host(), msg.latency)
		target := m.statusbar.Connection()
		if m.dsn == db.DemoDSN {
			target = "demo / main"
		}
		if m.profileName != "" {
			target = m.bookmarkProfile() + " · " + target
		}
		m.closeComparison()
		m.setSQLTarget(target)
		m.statusbar.SetStatus("loading schema…")
		cmd = tea.Batch(m.loadSchemas(), m.initFavorites())
	case schemasMsg:
		demoStartup := m.demoStartup
		m.demoStartup = false
		m.finishWork(schemaWork, msg.err != nil)
		m.invalidateCommands()
		m.sidebar.SetSchemas(msg.entries)
		if msg.err != nil {
			m.finishPage()
			m.tableview.SetError(msg.err.Error())
			if m.cancelSelection != nil {
				m.cancelSelection()
				m.selection, m.cancelSelection = nil, nil
			}
			m.layout()
			m.statusbar.SetStatus("schema error")
		} else {
			if !msg.afterSQL && m.cancelQuery == nil {
				m.statusbar.SetStatus("ready")
			}
			if m.restoreTable != nil {
				return m.resumeTable()
			}
			if demoStartup && m.tableview.TableName() == "" {
				m.sidebar.SelectTable("main", "orders")
				cmd = m.loadTable("main", "orders", 0, true)
				// The draft can change before the initial catalog arrives.
				if m.queryeditor.SQL() == db.DemoQuery {
					cmd = tea.Batch(cmd, m.queryeditor.Run())
				}
			} else {
				cmd = m.resumeSelection()
			}
		}
	case checkedTable:
		return m.openCheckedTable(msg)
	case sidebar.TableSelectedMsg:
		cmd = m.openTable(msg)
	case tableview.FollowMsg:
		cmd = m.navigate(location{target: sidebar.TableSelectedMsg(msg)}, followLink)
	case tableview.RequestPageMsg:
		if msg.Schema == m.tableview.Schema() && msg.Table == m.tableview.TableName() && m.tableview.DataActive() {
			cmd = m.loadTable(msg.Schema, msg.Table, msg.Page, false)
		}
	case tableview.RefreshMsg:
		if msg.Schema == m.tableview.Schema() && msg.Table == m.tableview.TableName() {
			cmd = m.refreshTable()
		}
	case tableview.CopiedMsg:
		m.statusbar.SetStatus("copied to clipboard")
	case tableview.CopyErrMsg:
		m.statusbar.SetStatus("copy failed: " + msg.Err.Error())
	case relatedMsg:
		m.tableview.SetRelated(msg.result)
	case pickerResult:
		m.finishPicker(msg)
	case reportCenterResult:
		m.finishReportCenter(msg)
	case globalNamesMsg, globalMatches, globalBookmarkMsg:
		return m.finishGlobalSearch(msg)
	case slowTableMsg:
		if msg.owner.Err() == nil {
			m.tableview.ShowSkeleton(msg.columns)
		}
	case tableview.EditExpiredMsg:
		m.tableview.ExpireEdit(msg)
	case tableMsg:
		m.invalidateCommands()
		edit := m.pendingEdit
		move := m.recordMove
		m.finishPage()
		if msg.changed {
			return m.refreshTable()
		}
		m.demoCities = msg.cities
		m.finishWork(pageWork, msg.err != nil)
		if msg.err != nil {
			m.tableview.SetError(msg.err.Error())
			m.layout()
			m.statusbar.SetStatus("table error")
			return nil
		}
		m.tableview.SetData(msg.result)
		m.tableview.SetStructure(msg.columns)
		if !m.tableview.Restore(msg.view, msg.cities) {
			m.tableview.SetError("Previous record unavailable on this page. Press r to reload.")
			m.layout()
			return nil
		}
		m.statusbar.SetStatus("")
		m.restoreTableLayout(msg.view)
		m.focusObject("column")
		m.layout()
		if edit != nil {
			if m.reducedMotion {
				m.statusbar.SetStatus("cell saved")
			} else {
				cmd = m.tableview.HighlightEdit(edit)
			}
		}
		cmd = tea.Batch(cmd, m.advanceRecordMove(move))
	case metadataMsg:
		m.invalidateCommands()
		m.finishWork(metadataWork, msg.indexErr != nil || msg.linkErr != nil)
		m.tableview.SetIndexes(msg.indexes)
		m.focusObject("index")
		if msg.indexErr != nil {
			m.tableview.SetIndexError(msg.indexErr)
		}
		m.tableview.SetForeignKeys(msg.keys, msg.linkErr)
	case totalRowsMsg:
		m.finishWork(countWork, msg.err != nil)
		if msg.err == nil {
			m.tableview.SetTotalRows(msg.total)
		}
	case queryeditor.CompletionMsg:
		m.queryeditor, cmd = m.queryeditor.Update(msg)
	case editorDone:
		return m.finishEditor(msg)
	case dialogResult:
		return m.finishDialog(msg)
	case quickLookReport:
		m.finishQuickLookReport(msg)
	case reportResult:
		return m.finishReport(msg)
	case templateEditResult:
		m.finishTemplateEdit(msg)
	case templateVersionResult:
		m.finishTemplateVersion(msg)
	case draftHistoryMsg:
		m.receiveDraftHistory(msg)
	case historyResult:
		return m.finishHistory(msg)
	case favoritesResult:
		m.finishFavorites(msg)
	case homeResult:
		m.finishHome(msg)
	case homeOverviewResult:
		m.finishHomeOverview(msg)
	case favoriteChange:
		return m.finishFavoriteChange(msg)
	case checkedFavorite:
		return m.finishFavoriteCheck(msg)
	case queryeditor.ExecuteQueryMsg:
		return m.takeSubmission(msg)
	case queryMsg:
		if msg.buffer == m.sqlBuffer && msg.next == nil {
			m.invalidateCommands()
		}
		return m.receiveSQL(msg)
	case sqlFileResult:
		return m.finishSQLFile(msg)
	default:
		cmd = m.input(msg)
	}
	return cmd
}

func (m *Model) input(msg tea.Msg) tea.Cmd {
	var cmd tea.Cmd
	press, isKey := msg.(tea.KeyPressMsg)
	k := press.String()
	if isKey && k == "ctrl+c" {
		return m.requestQuit()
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
	if isKey && k == "f12" {
		return m.reconnect()
	}
	if isKey && k == "ctrl+x" && m.cancelConnect != nil {
		m.cancelConnect()
		m.cancelConnect = nil
		m.running &^= connectionWork
		m.statusbar.SetStatus("cancelled")
		return nil
	}
	if isKey && k == "ctrl+x" && (m.cancelQuery != nil || m.queryeditor.Running()) {
		m.demoStartup = false
		m.stopQuery()
		if !m.hasRunningSQL() {
			m.running &^= sqlWork
		}
		m.statusbar.SetStatus("query cancelled")
		m.queryeditor, cmd = m.queryeditor.Update(queryeditor.QueryErrMsg{Err: context.Canceled})
		return cmd
	}
	if isKey && k == "ctrl+x" && m.activePanel == panelMain && m.cancelPage != nil {
		m.cancelTable()
		return nil
	}
	if isKey && m.activePanel == panelQuery && m.queryeditor.MultiCursor() && !m.queryeditor.Browsing() {
		switch k {
		case "esc", "f2", "ctrl+space", "ctrl+@", "f6", "ctrl+g":
			m.queryeditor, cmd = m.queryeditor.Update(msg)
			return cmd
		}
	}
	if cmd, handled := m.completionInput(msg); handled {
		return cmd
	}
	if m.vimEnabled {
		if cmd, handled := m.vimInput(msg); handled {
			return cmd
		}
	}
	typing := m.activePanel == panelQuery || m.sidebar.Filtering()
	if isKey && !typing {
		if canonical, ok := m.keyAction[k]; ok {
			k = canonical
			if k == "" {
				return nil
			}
			msg = tea.KeyPressMsg{Code: rune(k[0]), Text: k}
		}
	}
	if isKey && m.activePanel == panelQuery {
		switch k {
		case "alt+up", "alt+down":
			if !m.queryeditor.Browsing() {
				m.selectSQLScope(k == "alt+up")
				return nil
			}
		case "ctrl+s":
			return m.bufferAction("buffer-save")
		case "ctrl+r":
			if !m.queryeditor.Browsing() && m.dirty() && m.queryeditor.SQL() != "" {
				m.confirmDiscard("Clear SQL draft?", clearBufferDialog)
				return nil
			}
		}
	}
	if isKey && (k == "space" || k == "f2") && m.openQuickLook(k) {
		return nil
	}
	if isKey && k == m.motionKey("i") && m.activeGrid() != nil {
		m.inspectCell()
		return nil
	}
	if isKey && k == "f7" {
		m.openColumns()
		return nil
	}
	if isKey && k == "f3" {
		return m.openHistory()
	}
	if isKey && k == "f4" {
		return m.showPlan()
	}
	if isKey && m.activePanel == panelQuery && m.resultKey(k) {
		return nil
	}
	if isKey && k == "f6" && m.activePanel == panelQuery && !m.queryeditor.Browsing() {
		return m.runStatement()
	}
	if isKey && k == "ctrl+g" && m.activePanel == panelQuery && !m.queryeditor.Browsing() {
		return m.editExternally()
	}
	if isKey && k == "f10" && m.activePanel == panelQuery && m.queryeditor.CanFormat() {
		return m.previewFormat()
	}
	if isKey && k == m.keyLabel["J"] && m.activePanel == panelQuery && m.queryeditor.Browsing() {
		m.openJSON()
		return nil
	}
	if isKey && (k == "f1" || (k == "?" && !typing)) {
		m.showHelp, m.helpOffset = true, 0
		return nil
	}
	if isKey && k == "f" && m.activePanel == panelQuery && m.queryeditor.Browsing() && m.filterDemoCity() {
		m.focus(panelMain)
		return m.transition()
	}
	if isKey && !m.sidebar.Filtering() {
		switch k {
		case "tab", "shift+tab":
			return m.cyclePanel(k == "shift+tab")
		case "esc":
			if m.queryeditor.FocusMode() {
				m.toggleSQLFocus()
				return nil
			}
			if m.activePanel == panelQuery && !m.queryeditor.Browsing() {
				return m.toggleQuery()
			}
			if m.activePanel == panelMain {
				if m.tableview.ClearFilter() {
					m.layout()
					return nil
				}
				if m.tableview.Bookmark().Query.Active() {
					return m.applyQuery(db.TableQuery{})
				}
				m.focus(panelSidebar)
				return m.transition()
			}
		case "ctrl+f":
			if m.activePanel == panelQuery {
				return m.toggleZoom()
			}
		}
		if !typing {
			if k == "ctrl+s" {
				if object, ok := m.focusedObject(); ok {
					return m.starEntry(objectEntry(object))
				}
				return nil
			}
			if m.activePanel == panelMain && k == "F" && len(m.tableview.Bookmark().Query.Filters) > 0 {
				return m.manageFilters()
			}
			if m.activePanel == panelMain && m.tableview.DataActive() {
				switch k {
				case "P":
					m.togglePin()
					return nil
				case "e":
					return m.startEdit()
				case "J":
					m.openJSON()
					return nil
				case "o":
					return m.followRecord()
				case "O":
					return m.showChildren()
				case "s":
					return m.sortColumn()
				case "f":
					return m.startFilter()
				case "V":
					return m.previewSQL()
				case "=":
					return m.filterSelected()
				}
			}
			switch k {
			case "q":
				return m.requestQuit()
			case "t":
				m.toggleTheme()
				return nil
			case "b":
				return m.toggleExplorer()
			case "/":
				m.focus(panelSidebar)
				m.sidebar, cmd = m.sidebar.Update(msg)
				return tea.Batch(cmd, m.transition())
			case "backspace":
				if f := m.locationBack; f != nil {
					m.locationBack = nil
					m.setLocationFocus(*f)
					return m.transition()
				}
				return m.goBack(len(m.back) - 1)
			case "c":
				return m.connections()
			case ":":
				if m.showQuery {
					m.focus(panelQuery)
					return m.transition()
				}
				return m.toggleQuery()
			case "r":
				if m.activePanel == panelSidebar && m.pool != nil {
					return m.loadSchemas()
				}
			}
		}
	}
	// Typing takes priority over a pending pane resize.
	if m.reveal != nil && m.activePanel == panelQuery && !m.queryeditor.Browsing() {
		_, paste := msg.(tea.PasteMsg)
		if paste || press.Text != "" {
			m.snapLayout()
		}
	}
	opening := m.expansionTarget(k)
	switch m.activePanel {
	case panelSidebar:
		m.sidebar, cmd = m.sidebar.Update(msg)
	case panelMain:
		m.tableview, cmd = m.tableview.Update(msg)
	case panelQuery:
		m.queryeditor, cmd = m.queryeditor.Update(msg)
	}
	if opening != nil && opening.Detail() {
		return tea.Batch(cmd, m.paintExpansion(recordReveal{newMotion(m.session), opening}))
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
	case m.inbox.panel != nil:
		v.Content = m.inbox.view(m.width, m.height)
	case m.home != nil:
		if m.mouseEnabled {
			v.MouseMode = tea.MouseModeCellMotion
		}
		v.Content = m.homeView()
	case m.themeEditor != nil:
		v.Content = m.themeEditorView()
	case m.health.panel != nil:
		v.Content = m.healthView()
	case m.clients != nil:
		v.Content = m.clientManagerView()
	case m.connmanager.Active():
		v.Content = m.connmanager.View()
	case m.showHelp:
		v.Content = m.helpView()
	case m.picker != nil && m.picker.global != nil && m.dialog == nil:
		v.Content = m.globalSearchView()
	case m.cell != nil:
		bar, _ := m.workspaceBar()
		v.Content = bar + "\n" + m.cell.View(m.width, m.height-1)
	case m.looking():
		if m.mouseEnabled {
			v.MouseMode = tea.MouseModeCellMotion
		}
		v.Content = m.quickLookView()
	case m.dialog != nil && m.dialog.mode == reportDialog:
		v.Content = m.reportView()
	case m.picker != nil && m.picker.center != nil:
		v.Content = m.reportCenterView()
	case m.dialog.editingTemplate():
		v.Content = m.templateView()
	case m.dialog != nil && m.dialog.plan != nil:
		if m.mouseEnabled {
			v.MouseMode = tea.MouseModeCellMotion
		}
		v.Content = m.planView()
	case m.dialog != nil && m.dialog.profile != nil && m.dialog.profile.overview != nil:
		if m.mouseEnabled {
			v.MouseMode = tea.MouseModeCellMotion
		}
		v.Content = m.overviewView()
	case m.environments != nil && m.dialog == nil:
		v.Content = m.environmentView()
	case m.comparison != nil:
		bar, _ := m.workspaceBar()
		v.Content = bar + "\n" + m.comparison.view(m.width, m.height-1)
		if m.dialog != nil {
			v.Content = m.dialogView(v.Content)
		}
	case m.tree != nil && m.dialog == nil:
		bar, _ := m.workspaceBar()
		v.Content = bar + "\n" + m.tree.View(m.width, m.height-1)
	default:
		if m.mouseEnabled {
			v.MouseMode = tea.MouseModeCellMotion
		}
		bar, _ := m.workspaceBar()
		top, q := m.panelHeights()
		var body string
		if top > 0 {
			if (m.zoomed && m.activePanel == panelSidebar) || (m.width < 68 && m.activePanel == panelSidebar) {
				body = m.sidebar.ViewWithProgress(m.progress.marker())
			} else {
				body = m.tableview.ViewWithNavigation(m.nextPageKey(), m.recordMove.marker())
			}
		}
		if q > 0 {
			if body != "" {
				body += "\n"
			}
			body += m.sqlView(top, q)
		}
		if m.width >= 68 && m.leftWidth() > 0 && !(m.zoomed && m.activePanel == panelSidebar) {
			side := m.sidebar.ViewWithProgress(m.progress.marker())
			if n := m.inspectorHeight(); n > 0 {
				side += "\n" + m.tableview.Inspector(m.leftWidth(), n)
			}
			body = lipgloss.JoinHorizontal(lipgloss.Top, side, body)
		}
		v.Content = strings.Join([]string{bar, body, components.Surface(m.width, 1, theme.Active.Bar, m.shortHelp())}, "\n")
		if m.picker != nil {
			v.Content = m.switcherView(v.Content)
		}
		if m.columns != nil {
			v.Content = m.columnView(v.Content)
		}
		if m.dialog != nil {
			v.Content = m.dialogView(v.Content)
		}
	}
	if m.quitPrompt != nil && m.width >= 32 && m.height >= 12 {
		v.Content = m.renderDialog(m.quitPrompt, v.Content)
	}
	if (m.home != nil || m.inbox.panel != nil) && (os.Getenv("NO_COLOR") != "" || os.Getenv("TERM") == "dumb") {
		v.Content = ansi.Strip(v.Content)
	}
	return v
}

func (m *Model) toggleTheme() {
	m.manualTheme = true
	m.sessionPalette = theme.Toggle()
	m.restyle()
}

func (m *Model) filterDemoCity() bool {
	if !m.demoResults || m.demoCities == nil {
		return false
	}
	data, row := m.queryeditor.SelectedResult()
	return data != nil && row < len(data.Rows) && m.tableview.FilterOrders(m.demoCities, data.Rows[row][0])
}
