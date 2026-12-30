package tui

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/sahilm/fuzzy"

	"github.com/lealencar/lazydb/internal/bookmark"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/theme"
	"github.com/lealencar/lazydb/internal/tui/components"
	"github.com/lealencar/lazydb/internal/tui/components/sidebar"
)

type switcher struct {
	global           *globalSearch
	center           *reportCenter
	client           string
	clientBrowser    bool
	relationships    *relationshipMap
	title, note      string
	sparklineSource  *db.QueryResult
	cancel           context.CancelFunc
	history, loading bool
	favorites        bool
	filter           string
	row              int
	matched          string
	catalog          bool
	entries          []paletteEntry
	source           []paletteEntry
	labels           []string
}

func (p *switcher) commands() bool { return p.title == "" && !p.history }

func (w *workspace) invalidateCommands() {
	if p := w.picker; p != nil && p.commands() {
		// Keep the highlighted entry until the replacement list is ready.
		p.source, p.labels = nil, nil
	}
}

func (m *workspace) closePicker() {
	if m.picker != nil && m.picker.cancel != nil {
		m.picker.cancel()
	}
	m.running &^= searchWork
	m.failed &^= searchWork
	m.picker = nil
}

func (m *Model) workspaceKey(k tea.KeyPressMsg) (tea.Cmd, bool) {
	key := k.String()
	if m.confirming {
		m.confirming = false
		if key == "y" {
			m.closeCurrent()
		}
		return nil, true
	}
	if m.picker != nil {
		if m.picker.commands() && (key == "ctrl+p" || key == "ctrl+r") {
			m.paletteKey(key)
			return nil, true
		}
		if m.picker.history && (key == "ctrl+s" || key == "ctrl+d") {
			if rows := m.matches(); !m.picker.loading && m.picker.row < len(rows) {
				return m.updateHistory(key, rows[m.picker.row].value), true
			}
			return nil, true
		}
		switch key {
		case "f2":
			if entries := m.matches(); m.picker.row < len(entries) && entries[m.picker.row].action == "report" {
				return m.lookAtReport(entries[m.picker.row].value), true
			}
		case "ctrl+e":
			if m.picker.clientBrowser {
				m.manageClients()
			}
		case "ctrl+s":
			if entries := m.matches(); m.picker.row < len(entries) {
				return m.starEntry(entries[m.picker.row]), true
			}
		case "esc", "ctrl+k":
			m.closePicker()
		case "up":
			m.picker.row = max(0, m.picker.row-1)
		case "down":
			m.picker.row = max(0, min(len(m.matches())-1, m.picker.row+1))
		case "enter":
			if entries := m.matches(); m.picker.row < len(entries) {
				return m.chooseEntry(entries[m.picker.row]), true
			}
		case "ctrl+u":
			return m.filterPicker(""), true
		case "backspace":
			r := []rune(m.picker.filter)
			if len(r) == 0 && m.picker.client != "" {
				m.showClients(m.picker.client)
				return nil, true
			}
			if len(r) == 0 && (m.picker.catalog || m.picker.favorites) {
				m.closePicker()
				m.picker = &switcher{row: m.current}
				return nil, true
			}
			return m.filterPicker(string(r[:max(0, len(r)-1)])), true
		default:
			if k.Text != "" {
				return m.filterPicker(m.picker.filter + render.Cell(k.Text)), true
			}
		}
		return nil, true
	}
	if !m.prefix {
		switch key {
		case "ctrl+b":
			m.prefix = true
			return nil, true
		case "ctrl+k":
			m.picker = &switcher{row: m.current}
			return nil, true
		}
		return nil, false
	}
	m.prefix = false
	for _, a := range m.bufferShortcuts() {
		if key == a.key {
			return m.bufferAction(a.action), true
		}
	}
	switch key {
	case "/":
		return m.openGlobalSearch(), true
	case "[", "]":
		delta := 1
		if key == "[" {
			delta = -1
		}
		i := slices.Index(m.buffers, m.sqlBuffer)
		return m.selectBuffer(m.buffers[(i+len(m.buffers)+delta)%len(m.buffers)]), true
	case "?":
		m.showHelp = true
		m.helpOffset = 0
	case "w", "g":
		m.picker = &switcher{row: m.current}
	case ".":
		m.showLocation()
	case "s":
		m.showClients(m.clientName)
	case "0":
		m.showHome()
	case "m":
		return m.openBookmarks(), true
	case "backspace":
		m.showTrail()
	case "x":
		m.confirming = len(m.tabs) > 1
	case "z":
		return m.toggleZoom(), true
	case "b":
		return m.toggleExplorer(), true
	case "h", "j", "k", "l", "up", "down", "left", "right":
		return m.move(key), true
	case "r":
		return m.resetSplits(), true
	default:
		return m.tabKey(key), true
	}
	return nil, true
}

type paletteEntry struct {
	bookmark             *bookmark.Entry
	relation             *db.ForeignKey
	title, detail, value string
	action, keyword      string
	tab, priority        int
	position             int
	table                sidebar.TableSelectedMsg
	isView               bool
}

func (m *Model) chooseEntry(e paletteEntry) tea.Cmd {
	if m.picker != nil && m.picker.commands() {
		m.palette.remember(e)
	}
	if e.action == "report-template" {
		return m.editReportTemplate(e.value)
	}
	if strings.HasPrefix(e.action, "client-") {
		return m.chooseClientEntry(e)
	}
	if m.picker != nil && m.picker.favorites && e.action == "table" {
		return m.checkFavorite(e.object())
	}
	m.closePicker()
	if strings.HasPrefix(e.action, "location-") {
		return m.chooseLocation(e)
	}
	if e.action == "buffer-select" {
		return m.selectBuffer(m.buffers[e.tab])
	}
	if e.action == "buffer-pair" {
		return m.splitWith(m.buffers[e.tab])
	}
	if strings.HasPrefix(e.action, "buffer-") {
		return m.bufferAction(e.action)
	}
	switch e.action {
	case "health":
		m.showHealth()
	case "location":
		m.showLocation()
	case "home":
		m.showHome()
	case "snippet", "restore":
		if e.action == "restore" && (m.dirty() || m.path != "") {
			b := m.addBuffer(e.value)
			if b == nil {
				m.notify("SQL history", errSQLText.Error())
				return nil
			}
			return m.selectBuffer(b)
		}
		cmd := m.move("j")
		if e.action == "snippet" {
			m.queryeditor.InsertSQL(e.value)
		} else {
			m.queryeditor.SetQuery(e.value)
		}
		return cmd
	case "preset":
		m.manualTheme = true
		m.sessionPalette = theme.Name(e.value)
		theme.Set(m.sessionPalette)
		m.restyle()
	case "edit-theme":
		m.openThemeEditor()
	case "appearance":
		m.appearanceProfile = e.value
		return m.useAppearance(m.cfg.AppearanceFor(e.value))
	case "bookmarks":
		return m.openBookmarks()
	case "save-bookmark":
		return m.saveBookmark()
	case "review-bookmark":
		m.reviewBookmark(*e.bookmark)
	case "history":
		return m.openHistory()
	case "reports":
		return m.openReports()
	case "report-center":
		return m.openReportCenter()
	case "template-history":
		return m.openVersionPicker()
	case "report-versions":
		return m.openTemplateVersions(e.value)
	case "agent-inbox":
		return m.inbox.open()
	case "report-editor":
		return m.openTemplatePicker()
	case "report-builder":
		m.openReportBuilder()
	case "report":
		return m.openReport(e.value)
	case "favorites":
		return m.openFavorites("")
	case "star":
		return m.starEntry(e)
	case "columns":
		m.openColumns()
	case "column-profile", "sample-overview":
		m.openColumnProfile(e.action == "sample-overview")
	case "sparkline":
		m.toggleSparkline()
	case "sparkline-order":
		m.showSparkline(e.tab)
	case "record", "record-close", "record-field":
		if g := m.activeGrid(); g != nil {
			return g.Key(e.value, 0, 0)
		}
	case "vim":
		m.vimEnabled = !m.vimEnabled
	case "inspect-cell":
		m.inspectCell()
	case "json":
		m.openJSON()
	case "statement":
		return m.runStatement()
	case "jump-error":
		m.queryeditor.JumpToError()
	case "expand-selection", "shrink-selection":
		m.selectSQLScope(e.action == "expand-selection")
	case "next-occurrence":
		cmd := m.move("j")
		m.queryeditor.SelectNextOccurrence()
		return cmd
	case "clear-cursors":
		m.queryeditor.ClearCursors()
		return m.move("j")
	case "format":
		return m.previewFormat()
	case "external-editor":
		return m.editExternally()
	case "plan":
		return m.showPlan()
	case "complete":
		cmd := m.move("j")
		return tea.Batch(cmd, m.completeSQL())
	case "edit":
		return m.startEdit()
	case "page", "results":
		return m.startExport(e.action, e.value)
	case "tab":
		m.activate(e.tab)
	case "table":
		return m.openTable(e.table)
	case "catalog":
		return m.openCatalog("")
	case "global":
		return m.openGlobalSearch()
	case "index", "column":
		return m.openObject(e)
	case "new":
		return m.openConnection(m.dsn, m.ssh)
	case "compare-environments":
		m.openEnvironment()
	case "connect":
		return m.connections()
	case "secret-guide":
		m.showSecretGuide()
	case "reconnect":
		return m.reconnect()
	case "sql":
		return m.move("j")
	case "theme":
		m.toggleTheme()
	case "explorer":
		return m.toggleExplorer()
	case "sort":
		return m.sortColumn()
	case "filter":
		return m.startFilter()
	case "preview":
		return m.previewSQL()
	case "result-sql":
		m.previewResultSQL()
	case "compare-drafts":
		m.openDraftComparison()
	case "compare-results":
		m.openComparison()
	case "filters":
		return m.manageFilters()
	case "drop-filter":
		return m.removeFilter(e.tab)
	case "match":
		return m.filterSelected()
	case "follow":
		return m.followRecord()
	case "children":
		return m.showChildren()
	case "relationships", "diagram":
		return m.showRelationships(e.action == "diagram")
	case "child":
		return m.followChild(*e.relation)
	case "trail":
		m.showTrail()
	case "back":
		return m.goBack(e.tab)
	case "clear":
		return m.applyQuery(db.TableQuery{})
	case "pin":
		m.togglePin()
		return m.move("right")
	case "reset-layout":
		m.resetTableLayout()
		return m.move("right")
	case "zoom":
		return m.toggleZoom()
	case "pane-layouts":
		m.openPaneLayouts()
	case "sql-focus":
		m.toggleSQLFocus()
	case "reset":
		return m.resetSplits()
	case "help":
		m.showHelp, m.helpOffset = true, 0
	case "view":
		m.tableview.SelectTab(e.tab)
		return m.move("right")
	case "refresh":
		return m.refreshTable()
	case "refresh-catalog":
		return m.loadSchemas()
	}
	return nil
}

func (m Model) paletteSource() ([]paletteEntry, []string) {
	entries := make([]paletteEntry, 0, len(m.tabs)+12)
	for i, w := range m.tabs {
		label := w.title()
		if w.clientName != "" {
			label = w.clientLabel() + "  " + label
		}
		entries = append(entries, paletteEntry{title: fmt.Sprintf("%d  %s", i+1, label), detail: w.statusbar.Connection(), action: "tab", tab: i})
	}
	entries = append(entries,
		paletteEntry{title: "Home", detail: "ctrl+b 0", action: "home", keyword: "home"},
		paletteEntry{title: "Location bar", action: "location", keyword: "location", detail: "ctrl+b ."},
		paletteEntry{title: "Client workspaces", detail: "ctrl+b s", action: "client-list", keyword: "clients"},
		paletteEntry{title: "Manage clients and environments", action: "client-manage", keyword: "manage"},
		paletteEntry{title: "Compare environments", action: "compare-environments", keyword: "environments"},
		paletteEntry{title: "Open SQL editor", detail: ":", action: "sql", keyword: "sql"},
		paletteEntry{title: "New tab", detail: "ctrl+b c", action: "new"},
		paletteEntry{title: "Connect to database", detail: "c", action: "connect"},
		paletteEntry{title: "Connection health", action: "health", keyword: "health"},
		paletteEntry{title: "Reconnect this tab", detail: "F12", action: "reconnect", keyword: "reconnect"},
		paletteEntry{title: "Toggle Explorer", detail: "ctrl+b b", action: "explorer"},
		paletteEntry{title: "Zoom pane", detail: "ctrl+b z", action: "zoom"},
		paletteEntry{title: "Reset splits", detail: "ctrl+b r", action: "reset"},
		paletteEntry{title: "Pane layouts", detail: "save / apply", action: "pane-layouts", keyword: "layouts"},
		paletteEntry{title: "Toggle color theme", detail: "t", action: "theme"},
		paletteEntry{title: "Edit theme", detail: "live preview", action: "edit-theme", keyword: "theme"},
		paletteEntry{title: "Keyboard shortcuts", detail: "F1", action: "help"},
	)
	if m.activePanel == panelQuery {
		title := "Focus mode for SQL editor"
		if m.queryeditor.FocusMode() {
			title = "Exit focus mode"
		} else if m.queryeditor.Browsing() {
			title = "Focus mode for SQL results"
		}
		entries = append(entries, paletteEntry{title: title, action: "sql-focus", keyword: "focus"})
	}
	if m.secretProfile != nil {
		entries = append(entries, paletteEntry{title: "Secret connection guide", action: "secret-guide", keyword: "secret"})
	}
	for _, a := range m.bufferShortcuts() {
		entries = append(entries, paletteEntry{title: a.title, detail: "ctrl+b " + a.key, action: a.action})
	}
	entries = append(entries,
		paletteEntry{title: "Global search", detail: "ctrl+b /", action: "global", keyword: "global"},
		paletteEntry{title: "Agent Inbox", detail: "MCP reviews", action: "agent-inbox", keyword: "inbox"},
		paletteEntry{title: "Search columns and indexes", detail: "#", action: "catalog"},
		paletteEntry{title: "Saved reports", detail: "preview / export", action: "reports", keyword: "reports"},
		paletteEntry{title: "Report Center", detail: "receipts / schedules", action: "report-center", keyword: "report center"},
		paletteEntry{title: "Report template editor", detail: "create / edit", action: "report-editor", keyword: "template"},
		paletteEntry{title: "Report template history", detail: "review / restore", action: "template-history", keyword: "versions"},
		paletteEntry{title: "Edit SQL in external editor", detail: "ctrl+g", action: "external-editor"},
		paletteEntry{title: "Search SQL history", detail: "F3", action: "history"},
		paletteEntry{title: "Search query bookmarks", detail: "ctrl+b m", action: "bookmarks", keyword: "bookmarks"},
		paletteEntry{title: "Save query bookmark", action: "save-bookmark"})
	if m.pool != nil {
		entries = append(entries, paletteEntry{title: "Complete SQL", detail: "F2", action: "complete"})
	}
	if m.activePanel == panelQuery && !m.queryeditor.Browsing() && !m.queryeditor.MultiCursor() {
		entries = append(entries,
			paletteEntry{title: "Expand SQL selection", detail: "alt+up", action: "expand-selection"},
			paletteEntry{title: "Shrink SQL selection", detail: "alt+down", action: "shrink-selection"})
	}
	if m.activePanel == panelQuery && m.queryeditor.CanJumpToError() {
		entries = append(entries, paletteEntry{title: "Jump to SQL error", detail: "alt+e", action: "jump-error"})
	}
	if m.queryeditor.CanSelectNext() {
		entries = append(entries, paletteEntry{title: "Select next occurrence", detail: "alt+n", action: "next-occurrence"})
	}
	if m.queryeditor.MultiCursor() {
		entries = slices.DeleteFunc(entries, func(e paletteEntry) bool { return e.action == "complete" || e.action == "external-editor" })
		entries = append(entries, paletteEntry{title: "Clear secondary cursors", detail: "esc", action: "clear-cursors"})
	}
	if m.pool != nil && strings.TrimSpace(m.queryeditor.SQL()) != "" {
		if !m.isCockroachDB() {
			entries = append(entries, paletteEntry{title: "Explain query plan", detail: "F4", action: "plan"})
		}
		if !m.queryeditor.MultiCursor() && !m.queryeditor.Browsing() && !m.queryeditor.Running() && !m.queryeditor.Completing() {
			entries = append(entries, paletteEntry{title: "Run selection or current statement", detail: "F6", action: "statement"})
		}
		if m.queryeditor.CanFormat() {
			entries = append(entries, paletteEntry{title: "Format SQL", detail: "F10", action: "format"})
		}
	}
	if g := m.columnGrid(); g != nil {
		entries = append(entries, paletteEntry{title: "Choose columns", detail: "F7", action: "columns"})
		if !g.Detail() {
			entries = append(entries, paletteEntry{title: "Column profile", detail: "stats", action: "column-profile", keyword: "stats"})
			entries = append(entries, paletteEntry{title: "Sample overview", detail: "histograms", action: "sample-overview", keyword: "overview"})
		}
		if !g.Detail() && len(g.Data.Rows) > 0 {
			title := "Show sparkline"
			if g.Sparkline != nil {
				title = "Hide sparkline"
			}
			entries = append(entries, paletteEntry{title: title, action: "sparkline"})
		}
	}
	if g := m.activeGrid(); g != nil && g.Data != nil && len(g.Data.Rows) > 0 {
		entries = append(entries, paletteEntry{title: "Inspect cell", detail: m.motionKey("i"), action: "inspect-cell"})
		if g.Detail() {
			entries = append(entries, paletteEntry{title: "Find field in record", detail: "/", action: "record-field", value: "/"},
				paletteEntry{title: "Return to grid", detail: "enter", action: "record-close", value: "enter"})
		} else {
			entries = append(entries, paletteEntry{title: "View record", detail: "enter", action: "record", value: "enter"})
		}
	}
	vim := "Enable Vim navigation"
	if m.vimEnabled {
		vim = "Disable Vim navigation"
	}
	entries = append(entries, paletteEntry{title: vim, detail: "grids", action: "vim"})
	grid, keys := m.tableview.Record()
	tableRow := m.tableview.DataActive() && grid.Data != nil && len(grid.Data.Rows) > 0
	canInspect := tableRow
	if m.activePanel == panelQuery && m.queryeditor.Browsing() {
		data, _ := m.queryeditor.SelectedResult()
		canInspect = data != nil && len(data.Rows) > 0
	}
	if canInspect {
		entries = append(entries, paletteEntry{title: "Inspect JSON cell", detail: "J", action: "json"})
	}
	if m.queryeditor.ResultSQL() != "" {
		entries = append(entries, paletteEntry{title: "Show SQL for current result", action: "result-sql"})
	}
	entries = append(entries, paletteEntry{title: "Compare SQL drafts", action: "compare-drafts", keyword: "drafts"})
	if m.queryeditor.CanCompareResults() {
		entries = append(entries, paletteEntry{title: "Compare SQL results", detail: "F11", action: "compare-results", keyword: "diff"})
	}
	entries = m.appendSnippets(entries)
	if len(m.back) > 0 {
		entries = append(entries, paletteEntry{title: "Jump back in navigation history", detail: "ctrl+b ⌫", action: "trail"})
	}
	entries = append(entries, paletteEntry{title: "Restore base appearance", action: "appearance"})
	for _, name := range slices.Sorted(maps.Keys(m.cfg.AppearanceProfiles)) {
		entries = append(entries, paletteEntry{title: "Appearance  " + name, action: "appearance", value: name})
	}
	for _, preset := range theme.Presets {
		entries = append(entries, paletteEntry{title: "Appearance  " + preset.Label, detail: "preset", action: "preset", value: string(preset.Name)})
	}
	for _, format := range []string{"csv", "json", "markdown", "html"} {
		label := strings.ToUpper(format)
		if format == "markdown" {
			label = "Markdown"
		}
		if m.tableview.DataActive() {
			entries = append(entries, paletteEntry{title: "Export table page as " + label, action: "page", value: format})
		}
		if data := m.queryeditor.Results(); data != nil && len(data.Columns) > 0 {
			entries = append(entries, paletteEntry{title: "Export SQL results as " + label, action: "results", value: format})
		}
	}
	if m.tableview.DataActive() {
		if !m.readOnly() && tableRow {
			entries = append(entries, paletteEntry{title: "Edit selected cell", detail: "e", action: "edit"})
		}
		entries = append(entries,
			paletteEntry{title: "Pin or unpin column", detail: "P", action: "pin"},
			paletteEntry{title: "Reset table column layout", detail: "including pin", action: "reset-layout"},
			paletteEntry{title: "Sort column", detail: "s", action: "sort"},
			paletteEntry{title: "Preview table SQL", detail: "V", action: "preview"},
			paletteEntry{title: "Filter column", detail: "f", action: "filter"})
		if tableRow {
			entries = append(entries,
				paletteEntry{title: "Filter by selected cell", detail: "=", action: "match"},
				paletteEntry{title: "Open child records", detail: "O", action: "children"})
			if len(keys) > 0 {
				entries = append(entries, paletteEntry{title: "Open parent record", detail: "o", action: "follow"})
			}
		}
	}
	if m.pool != nil && m.tableview.TableName() != "" {
		if !m.tableview.Blocked() {
			entries = append(entries, paletteEntry{title: "Report builder", detail: "from table", action: "report-builder", keyword: "builder"})
		}
		entries = append(entries,
			paletteEntry{title: "Relationship map", detail: "foreign keys", action: "relationships", keyword: "map"},
			paletteEntry{title: "Relationship diagram", detail: "ERD", action: "diagram", keyword: "diagram"})
	}
	if len(m.tableview.Bookmark().Query.Filters) > 0 {
		entries = append(entries, paletteEntry{title: "Remove a filter", detail: "F", action: "filters"})
	}
	if m.tableview.Bookmark().Query.Active() {
		entries = append(entries, paletteEntry{title: "Clear filters and sorting", detail: "esc", action: "clear"})
	}
	if m.tableview.TableName() != "" {
		entries = append(entries, paletteEntry{title: "Refresh table", detail: "r", action: "refresh"})
		for i, name := range []string{"Data", "Columns", "Indexes", "Foreign key links"} {
			key := fmt.Sprint(i + 1)
			if m.vimEnabled && m.tableview.BrowseGrid() != nil {
				key = "alt+" + key
			}
			entries = append(entries, paletteEntry{title: name, detail: key, action: "view", tab: i})
		}
	}
	entries = append(entries, paletteEntry{title: "Search favorites", detail: "*", action: "favorites"})
	if object, ok := m.focusedObject(); ok {
		title := "Add to favorites"
		if m.favorites.stars[object] {
			title = "Remove from favorites"
		}
		e := objectEntry(object)
		e.title, e.detail, e.action = title, e.title, "star"
		entries = append(entries, e)
	}
	if m.pool != nil {
		entries = append(entries, paletteEntry{title: "Refresh catalog", action: "refresh-catalog"})
	}
	m.rankCommands(entries[len(m.tabs):])
	for _, s := range m.sidebar.Schemas() {
		for _, t := range s.Tables {
			t.Schema = s.Name
			entries = append(entries, objectEntry(t))
		}
	}
	if m.clickHouse() {
		entries = slices.DeleteFunc(entries, clickHouseUnsupportedAction)
	}
	labels := make([]string, len(entries))
	for i, e := range entries {
		if k, ok := m.keyLabel[e.detail]; ok && e.action != "tab" && e.action != "record-field" {
			entries[i].detail = k
		}
		labels[i] = e.title
		switch e.action {
		case "tab":
			labels[i] += " " + e.detail
		case "compare-environments":
			labels[i] += " schema diff keyed data"
		case "client-manage":
			labels[i] += " production guard"
		case "pane-layouts":
			labels[i] += " save apply rename remove reset presets orientation"
		case "agent-inbox":
			labels[i] += " MCP activity approvals pending review"
		case "report-center":
			labels[i] += " templates receipts schedules"
		case "edit-theme":
			labels[i] += " editor preview appearance"
		case "report-editor":
			labels[i] += " create report template edit report from SQL draft"
		case "template-history":
			labels[i] += " versions diff restore"
		case "next-occurrence", "clear-cursors":
			labels[i] += " SQL multiple cursors"
		case "preset":
			labels[i] += " " + e.detail + " " + e.value
		case "relationships":
			labels[i] += " foreign keys graph"
		case "compare-drafts":
			labels[i] += " buffer versions history"
		case "compare-results":
			labels[i] += " diff"
		case "diagram":
			labels[i] += " ERD entity relationship"
		case "column-profile":
			labels[i] += " stats distribution"
		case "sample-overview":
			labels[i] += " histograms"
		}
	}
	return entries, labels
}

func (m Model) matches() []paletteEntry {
	// Cache the ranked list while the cursor moves or a spinner redraws.
	p := m.picker
	if p.catalog {
		return p.source
	}
	if p.source == nil {
		old := p.entries
		p.entries = nil
		p.source, p.labels = m.paletteSource()
		if p.matched == p.filter && p.row < len(old) {
			p.restoreCommand(old[p.row], m.current)
		}
	}
	return p.filtered()
}

func (p *switcher) filtered() []paletteEntry {
	if p.entries != nil && p.matched == p.filter {
		return p.entries
	}
	entries := p.source
	p.matched = p.filter
	if p.filter == "" {
		p.entries = entries
		return entries
	}
	var matches fuzzy.Matches
	if p.commands() {
		matches = p.commandMatches()
	} else {
		matches = fuzzy.Find(p.filter, p.labels)
	}
	p.entries = make([]paletteEntry, 0, len(matches))
	for _, hit := range matches {
		p.entries = append(p.entries, entries[hit.Index])
	}
	return p.entries
}

type switcherLayout struct {
	width, height, listWidth int
	first, rows              int
}

// Use the same list bounds for drawing and hit testing. Neither preview
// layout is a focusable or clickable part of the results.
func (m Model) switcherSize(count int) switcherLayout {
	l := switcherLayout{listWidth: min(68, m.width-2)}
	if m.width >= 108 && m.height >= 16 {
		l.width, l.height, l.rows = min(116, m.width-2), 14, 9
	} else {
		l.width = l.listWidth
		// Keep the query and preview in place as filtering narrows the list.
		l.rows = max(1, min(9, max(3, len(m.picker.source)), m.height-10))
		l.height = l.rows + 8 // borders, heading, query, three preview lines and hint
	}
	l.first = max(0, min(m.picker.row-l.rows/2, count-l.rows))
	return l
}

func (m Model) switcherView(background string) string {
	if m.picker.relationships != nil {
		return m.relationshipView(background)
	}
	entries := m.matches()
	layout := m.switcherSize(len(entries))
	w, start := layout.listWidth, layout.first
	var preview actionPreview
	if !m.picker.loading && m.picker.row < len(entries) {
		preview = m.palettePreview(entries[m.picker.row])
	}
	t := theme.Active
	title, placeholder := "Command palette", "Search tabs, tables and commands"
	compact := "enter select   esc close"
	hint := theme.Symbol("↑↓", "up/down") + " move   " + compact
	if m.picker.title != "" {
		title, placeholder = m.picker.title, "Filter choices"
	}
	if m.picker.clientBrowser {
		hint = "ctrl+e manage   enter select   esc close"
		if len(m.cfg.Clients) == 0 {
			placeholder = "No clients yet"
		}
		if m.picker.client != "" {
			hint = "ctrl+e manage   backspace clients   enter select   esc close"
		}
		compact = "^E manage  enter  esc"
	}
	if m.picker.history {
		title, placeholder, hint = "SQL history", "Search this connection", "enter open   ctrl+s star   ctrl+d delete   esc close"
		compact = "enter open ^S star ^D del"
	}
	if m.picker.commands() {
		placeholder, hint = "Tabs, tables and commands", "* favorites  # catalog  @ SQL history  enter select  esc close"
		title = m.paletteHeading(w-4, entries)
		if w < 60 {
			placeholder = "P pinned  R recent"
			if m.picker.row < len(m.tabs) {
				placeholder = "^P pin · R recent"
			}
		}
		if m.picker.filter == "" {
			compact = "* stars  # catalog  @ SQL"
		}
	}
	if m.picker.row < len(entries) && entries[m.picker.row].bookmark != nil {
		placeholder, hint = "Name, folder or description", "enter review   esc close"
	}
	if m.picker.row < len(entries) && entries[m.picker.row].action == "report" {
		hint, compact = "F2 Quick Look   enter review   esc close", "F2 Quick Look  enter  esc"
	}
	if m.picker.catalog {
		placeholder = "Table, view, column or index name"
	}
	if m.picker.favorites {
		placeholder, hint = "Search tables and views", "enter open  ctrl+s remove  esc close"
		compact = "ctrl+s remove  enter open"
		if m.cfg.History {
			placeholder = "Search tables, views and SQL"
		}
	} else if m.picker.row < len(entries) && entries[m.picker.row].action == "table" {
		action := "ctrl+s star"
		if m.favorites.stars[entries[m.picker.row].object()] {
			action = "ctrl+s unstar"
		}
		hint = action + "   enter open   esc close"
		compact = action + "  enter open"
	}
	if ansi.StringWidth(hint) > w-4 {
		hint = compact
	}
	query := m.picker.filter + components.Title(theme.Symbol("▏", "_"))
	if m.picker.filter == "" {
		query += components.Muted(placeholder)
	}
	if m.picker.note != "" {
		hint = m.picker.note
	}
	lines := []string{components.Title(ansi.Truncate(title, w-4, "…")), components.Title("/ ") + ansi.Truncate(query, w-6, "…")}
	for j := start; j < min(start+layout.rows, len(entries)); j++ {
		e := entries[j]
		title, detail := e.title, e.detail
		icon := components.Muted(theme.Symbol("·", "."))
		switch e.action {
		case "buffer-select", "buffer-pair":
			// A query can finish while the switcher is open.
			b := m.buffers[e.tab]
			switch {
			case b.review != "":
				title = "Review " + title
			case b.queryeditor.Running():
				title = "Running " + title
			}
		case "client-manage":
			if ansi.StringWidth(title) > w-9 {
				title = "Manage clients"
			}
		case "results", "page":
			// Keep formats distinguishable when the common prefix alone
			// would fill a compact palette row.
			if ansi.StringWidth(title) > w-9 {
				source := "SQL"
				if e.action == "page" {
					source = "page"
				}
				title = "Export " + source + " " + strings.ToUpper(e.value)
			}
		case "tab":
			tab := m.tabs[e.tab]
			icon = tab.indicator(e.tab == m.current)
			if m.pinned(tab) {
				title = "Pinned " + title
			}
			if tab.production {
				title = "PROD " + title
			}
			if e.tab == m.current {
				title = theme.Symbol("• ", "* ") + title
			}
			if activity := tab.activityLabel(); activity != "" {
				detail = activity
			}
		case "restore":
			icon = " "
		case "table":
			icon = components.Muted(theme.Symbol("▦", "#"))
		}
		if e.position > 0 {
			icon = components.Title("R")
			if e.position <= len(m.palette.Pins) {
				icon = components.Title("P")
			}
		}
		if m.picker.favorites || e.action == "table" && m.favorites.stars[e.object()] {
			icon = theme.Symbol("★", "*")
		}
		if j == m.picker.row && layout.width == w && preview.shortcut != "" &&
			ansi.StringWidth(preview.effect+preview.shortcut)+2 > w-4 {
			// Keep the key in the selected row if it won't fit beside the effect.
			detail = preview.shortcut
			title = ansi.Truncate(title, w-11-ansi.StringWidth(detail), "…")
		}
		line := components.Across(w-9, title, detail)
		style := lipgloss.NewStyle().Width(w - 7).Foreground(t.Fg)
		if j == m.picker.row {
			style = style.Bold(theme.Bold).Background(t.Selected)
			line = theme.Symbol("› ", "> ") + line
		} else {
			line = "  " + line
		}
		lines = append(lines, icon+" "+style.Render(line))
	}
	if m.picker.loading {
		lines = append(lines, components.Muted("Loading…"))
	} else if m.picker.client != "" && len(m.picker.source) == 0 {
		lines = append(lines, components.Title("No profiles"), components.Muted("Add saved profile names"), components.Muted("to profiles in config.json"))
	} else if len(entries) == 0 && m.picker.note == "" {
		lines = append(lines, components.Muted("No matches"))
	}
	for len(lines) < layout.rows+2 {
		lines = append(lines, "")
	}
	if layout.width == w && preview.effect != "" {
		lines = append(lines, preview.compact(w-4)...)
	}
	for len(lines) < layout.height-3 {
		lines = append(lines, "")
	}
	lines = append(lines, components.Muted(ansi.Truncate(hint, w-4, "…")))
	if layout.width > w && preview.effect != "" {
		side := preview.side(layout.width-w-5, layout.height-2)
		divider := components.Muted(theme.Symbol("  │  ", "  |  "))
		for i, line := range lines {
			lines[i] = line + strings.Repeat(" ", max(0, w-4-ansi.StringWidth(line))) + divider + side[i]
		}
	}
	dialog := components.Panel(layout.width, layout.height, true, strings.Join(lines, "\n"))
	return overlay(background, dialog, m.width, m.height, layout.width, layout.height)
}

func overlay(background, dialog string, width, height, w, h int) string {
	if width-w == 2 {
		// Hide stray row markers in the one-cell left margin. Leave the
		// styled right margin intact so the compositor keeps the width.
		dialog = " " + strings.ReplaceAll(dialog, "\n", "\n ")
		w++
	}
	background = lipgloss.NewStyle().Foreground(theme.Active.Border).Render(ansi.Strip(background))
	return lipgloss.NewCompositor(lipgloss.NewLayer(background), lipgloss.NewLayer(dialog).X((width-w)/2).Y((height-h)/2).Z(1)).Render()
}
