package tui

import (
	"context"
	"slices"

	tea "charm.land/bubbletea/v2"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/history"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/sshtunnel"
	"github.com/lealencar/lazydb/internal/tui/components/queryeditor"
	"github.com/lealencar/lazydb/internal/tui/components/sidebar"
	"github.com/lealencar/lazydb/internal/tui/components/statusbar"
	"github.com/lealencar/lazydb/internal/tui/components/tableview"
)

// Bind both requests and replies. F5 and a tab switch can reach Bubble Tea
// before the editor's ExecuteQueryMsg is delivered.
type tabMsg struct {
	tab *workspace
	msg tea.Msg
}

func bind(tab *workspace, cmd tea.Cmd) tea.Cmd {
	if cmd == nil {
		return nil
	}
	return func() tea.Msg {
		msg := cmd()
		switch v := msg.(type) {
		case tea.BatchMsg:
			for i, c := range v {
				v[i] = bind(tab, c)
			}
		case response, slowTableMsg, *panelReveal, *recordReveal, *progressCue, *recordMove, sidebar.TableSelectedMsg,
			tableview.RequestPageMsg, tableview.RefreshMsg, tableview.FollowMsg,
			tableview.CopiedMsg, tableview.CopyErrMsg, tableview.EditExpiredMsg, queryeditor.ExecuteQueryMsg:
			return tabMsg{tab, msg}
		}
		return msg
	}
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if cmd, handled := m.inbox.update(msg); handled {
		return m, cmd
	}
	wasLooking := m.looking()
	editingPanes := m.dialog != nil && m.dialog.panes != nil
	wasFocused := m.queryeditor.FocusMode()
	wasHealth := m.health.panel != nil
	wasInspecting := m.cell != nil
	previousHome := m.home
	cmd := m.dispatch(msg)
	if p := m.picker; p != nil && p.center != nil && !m.centerCurrent() {
		m.closeReportCenter()
	}
	// Connections, session review, the palette and shortcuts all enter
	// Profiles. Moving within its snapshot must not start another read.
	if h := m.home; h != nil && h.overview != nil && (previousHome == nil || previousHome.overview != h.overview) {
		cmd = tea.Batch(cmd, m.loadHomeOverview())
	}
	if p := m.picker; p != nil && p.global != nil {
		// A queued production review can arrive after search was opened.
		// Retire the search so no pending bookmark can replace that prompt.
		if m.dialog != nil {
			m.closePicker()
		} else if p.global.waitingForSchemas && m.running&schemaWork == 0 {
			cmd = tea.Batch(cmd, bind(m.workspace, m.filterGlobal(p.filter, p.global.loadColumns)))
		}
	}
	if m.dialog != nil && m.dialog.profile != nil {
		m.syncColumnProfile()
	}
	if m.motion.source != nil && !m.looking() {
		m.checkMotion(msg)
	}
	// Appended batches keep the same result. Errors and replacement pages
	// invalidate a draft, even if the next result has identical labels.
	if m.columns != nil {
		if g := m.columnGrid(); g == nil || g.Data != m.columns.source {
			m.columns = nil
		}
	}
	if m.picker != nil && m.picker.sparklineSource != nil {
		if g := m.columnGrid(); g == nil || g.Data != m.picker.sparklineSource {
			m.closePicker()
		}
	}
	// Preserve in-flight batches, but never leave the old cell on a
	// replacement page or issue a related-row read for viewer input.
	if m.cell != nil && !m.syncCell() {
		m.cell = nil
	}
	if wasInspecting || m.cell != nil {
		return m, cmd
	}
	// Opening, resizing or dismissing Quick Look must never schedule a
	// related-row read, even when the inspector would become visible.
	if m.looking() || wasLooking {
		m.syncQuickLook()
		return m, cmd
	}
	// Applying or resetting a preset may expose an inspector. A layout
	// command alone should never schedule a related-row query.
	if editingPanes || m.dialog != nil && m.dialog.panes != nil {
		return m, cmd
	}
	// Retain an existing inspector preview while hidden. Restoring the
	// layout alone must never issue a related-row query.
	if m.queryeditor.FocusMode() || wasFocused {
		return m, cmd
	}
	if wasHealth || m.health.panel != nil || m.inbox.panel != nil {
		return m, cmd
	}
	return m, tea.Batch(cmd, bind(m.workspace, m.syncPreview()))
}

func (m *Model) dispatch(msg tea.Msg) tea.Cmd {
	switch msg.(type) {
	case tea.KeyPressMsg, tea.MouseClickMsg, tea.MouseReleaseMsg:
		m.drag = noDivider
	}
	switch msg.(type) {
	case tea.KeyPressMsg, tea.PasteMsg, tea.MouseClickMsg, tea.MouseWheelMsg, tea.WindowSizeMsg:
		m.interruptCues()
	}
	if event, ok := msg.(tabMsg); ok {
		if event.tab.session.Err() != nil {
			return nil
		}
		owner := *m
		owner.workspace = event.tab
		return bind(event.tab, owner.process(event.msg))
	}
	if m.quitPrompt != nil {
		switch v := msg.(type) {
		case tea.KeyPressMsg:
			switch v.String() {
			case "esc":
				m.quitPrompt = nil
			case "ctrl+y":
				return tea.Quit
			default:
				m.scrollDialog(m.quitPrompt, v.String())
			}
			return nil
		case tea.KeyMsg, tea.PasteMsg, tea.MouseMsg:
			return nil
		}
	}
	if result, ok := msg.(healthResult); ok {
		return m.finishHealth(result)
	}
	if m.health.panel != nil {
		switch v := msg.(type) {
		case tea.KeyPressMsg:
			return m.healthKey(v)
		case tea.KeyMsg, tea.PasteMsg, tea.MouseMsg:
			return nil
		}
	}
	if m.inbox.panel != nil {
		switch msg.(type) {
		case tea.KeyMsg, tea.PasteMsg, tea.MouseMsg:
			return m.agentInboxInput(msg)
		}
	}
	if m.home != nil {
		switch msg.(type) {
		case tea.KeyMsg, tea.PasteMsg, tea.MouseMsg:
			cmd := m.homeInput(msg)
			return bind(m.workspace, cmd)
		}
	}
	if k, ok := msg.(tea.KeyPressMsg); ok && (k.String() == "ctrl+c" ||
		k.String() == "q" && m.clients == nil && m.connmanager.CanManageClients()) {
		return m.requestQuit()
	}
	if m.cell != nil {
		switch msg.(type) {
		case tea.KeyMsg, tea.PasteMsg, tea.MouseMsg:
			if k, ok := msg.(tea.KeyPressMsg); ok && k.String() == "ctrl+x" && m.dialog == nil && m.cancelQuery != nil {
				return bind(m.workspace, m.input(msg))
			}
			if m.cell.Input(msg, m.width, m.height-1) {
				m.cell = nil
			}
			return nil
		}
	}
	if m.themeEditor != nil {
		switch msg.(type) {
		case tea.KeyMsg, tea.PasteMsg, tea.MouseMsg:
			return m.themeEditorInput(msg)
		}
	}
	if m.clients != nil {
		switch msg.(type) {
		case tea.KeyMsg, tea.PasteMsg, tea.MouseMsg:
			return m.clientInput(msg)
		}
	}
	if k, ok := msg.(tea.KeyPressMsg); ok && m.connmanager.CanManageClients() {
		switch k.String() {
		case "ctrl+t":
			m.showHealth()
			return nil
		case "ctrl+e":
			m.manageClients()
			return nil
		case "H":
			m.showHome()
			return nil
		}
	}
	if m.picker != nil && m.picker.global != nil && m.dialog == nil {
		switch msg.(type) {
		case tea.KeyMsg, tea.PasteMsg, tea.MouseMsg:
			cmd := m.globalSearchInput(msg)
			return bind(m.workspace, cmd)
		}
	}
	if m.picker != nil && m.picker.center != nil && m.dialog == nil {
		switch msg.(type) {
		case tea.KeyMsg, tea.PasteMsg, tea.MouseMsg:
			return bind(m.workspace, m.reportCenterInput(msg))
		}
	}
	if !m.connmanager.Active() && !m.showHelp && m.canSwitchDuringActivity() {
		if cmd, handled := m.activityNavigation(msg); handled {
			return bind(m.workspace, cmd)
		}
	}
	if m.dialog != nil && !m.connmanager.Active() && !m.showHelp {
		switch msg.(type) {
		case tea.KeyMsg, tea.PasteMsg, tea.MouseMsg:
			// A confirmed profile retry replaces the workspace owner.
			cmd := m.dialogInput(msg)
			return bind(m.workspace, cmd)
		}
	}
	if m.environments != nil {
		switch msg.(type) {
		case tea.KeyMsg, tea.PasteMsg, tea.MouseMsg:
			return bind(m.workspace, m.environmentInput(msg))
		}
	}
	if m.comparison != nil {
		switch v := msg.(type) {
		case tea.KeyPressMsg:
			return m.comparisonKey(v.String())
		case tea.KeyMsg, tea.PasteMsg, tea.MouseMsg:
			return nil
		}
	}
	if m.columns != nil {
		switch v := msg.(type) {
		case tea.KeyPressMsg:
			if v.String() == "ctrl+c" || v.String() == "ctrl+x" && m.cancelQuery != nil {
				return bind(m.workspace, m.input(v))
			}
			m.columnKey(v)
			return nil
		case tea.PasteMsg:
			m.columns.search(m.columns.filter + render.Cell(v.Content))
			return nil
		case tea.MouseMsg:
			if m.mouseEnabled {
				m.columnMouse(v)
			}
			return nil
		case tea.KeyMsg:
			return nil
		}
	}
	if m.tree != nil {
		switch v := msg.(type) {
		case tea.KeyPressMsg:
			return bind(m.workspace, m.treeKey(v.String()))
		case tea.KeyMsg, tea.PasteMsg, tea.MouseMsg:
			return nil
		}
	}
	if m.filter != nil {
		switch msg.(type) {
		case tea.KeyMsg, tea.PasteMsg:
			return bind(m.workspace, m.editFilter(msg))
		case tea.MouseClickMsg:
			m.filter = nil
			return nil
		case tea.MouseMsg:
			return nil
		}
	}
	if m.picker != nil && m.picker.relationships != nil {
		switch v := msg.(type) {
		case tea.KeyPressMsg:
			return bind(m.workspace, m.relationshipKey(v.String()))
		case tea.KeyMsg, tea.MouseMsg, tea.PasteMsg:
			return nil
		}
	}
	if !m.connmanager.Active() && !m.showHelp && m.picker == nil && !m.confirming && !m.prefix {
		if g := m.activeGrid(); g != nil && g.FieldInput(msg) {
			return nil
		}
	}
	if paste, ok := msg.(tea.PasteMsg); ok && (m.picker != nil || m.confirming || m.prefix) {
		if m.picker != nil {
			return bind(m.workspace, m.filterPicker(m.picker.filter+render.Cell(paste.Content)))
		}
		return nil
	}
	if key, ok := msg.(tea.KeyPressMsg); ok && !m.connmanager.Active() && !m.showHelp {
		if cmd, handled := m.workspaceKey(key); handled {
			return bind(m.workspace, cmd)
		}
	}
	if mouse, ok := msg.(tea.MouseMsg); ok && m.mouseEnabled && !m.showHelp && !m.connmanager.Active() {
		cmd := m.mouse(mouse)
		return bind(m.workspace, cmd)
	}
	cmd := m.process(msg)
	return bind(m.workspace, cmd)
}

func (m *Model) addWorkspace(dsn string) {
	m.addWorkspaceFor(dsn, nil, nil)
}

func newWorkspace(dsn string, ssh *sshtunnel.Config) *workspace {
	ctx, cancel := context.WithCancel(context.Background())
	return &workspace{dsn: dsn, ssh: ssh, session: ctx, cancelSession: cancel, sidebar: sidebar.New(), tableview: tableview.New(), statusbar: statusbar.New()}
}

func (m *Model) addWorkspaceFor(dsn string, ssh *sshtunnel.Config, profile *config.Connection) {
	if m.workspace != nil {
		m.stopMotion()
	}
	w := newWorkspace(dsn, ssh)
	w.sqlTarget = "offline"
	w.sqlBuffer = w.addBuffer("")
	w.skipCount = m.cfg.SkipCount
	if dsn != "" || profile != nil && profile.HasSecretRef() {
		// Establish ownership before initializing the editor and history.
		// An explicit choice wins even for aliases with identical DSNs.
		if profile != nil {
			m.openedProfile = m.openedProfile || dsn != "" && dsn != db.DemoDSN
			w.profileName, w.clientName = profile.Name, m.cfg.ClientForProfile(profile.Name)
			w.production, w.keyring = profile.Production, profile.Keyring != ""
			if profile.HasSecretRef() {
				w.secretProfile = new(*profile)
			}
		} else if m.workspace != nil && m.dsn == dsn && m.ssh == ssh {
			w.profileName, w.clientName = m.profileName, m.clientName
		}
		if w.secretProfile == nil {
			m.inheritGuards(w)
			w.initHistory(m.cfg)
		}
		w.statusbar.SetStatus("connecting…")
	}
	m.tabs = append(m.tabs, w)
	m.workspace, m.current = w, len(m.tabs)-1
	m.startBrowser()
	m.snapLayout()
}

func (w *workspace) hasTarget() bool {
	return w.dsn != "" || w.secretProfile != nil
}

// Compare targets without reading other secrets or keeping the resolved
// URL. Only a live connection command can supply a secret fingerprint.
func (w *workspace) resolvedID() string {
	if w.secretProfile != nil {
		return w.secretID
	}
	return dsnID(w.dsn)
}

func (m *Model) inheritGuards(w *workspace) {
	production, keyring := m.targetGuards(w.resolvedID(), w.secretProfile)
	w.production = w.production || production
	w.keyring = w.keyring || keyring
}

func (m *Model) targetGuards(id string, secret *config.Connection) (production, keyring bool) {
	for _, profile := range m.cfg.Connections {
		sameRef := secret != nil && secret.HasSecretRef() && profile.SecretRef == secret.SecretRef && profile.OPFields == secret.OPFields
		if profile.Production && (sameRef || dsnID(profile.DSN()) == id) {
			production = true
			break
		}
	}
	// A duplicate must preserve the guard even after profile removal.
	for _, existing := range m.tabs {
		if existing.resolvedID() == id {
			production = production || existing.production
			keyring = keyring || existing.keyring
		}
	}
	return production, keyring
}

func (w *workspace) initHistory(cfg *config.Config) {
	if !cfg.History {
		return
	}
	if path, err := config.Path(); err == nil {
		target := w.dsn
		if w.clientName != "" || w.secretProfile != nil {
			target = w.targetKey()
		} else if w.ssh != nil {
			target = "ssh:" + w.ssh.User + "@" + w.ssh.Address() + "\x00" + w.dsn
		}
		w.queries = history.New(path, target)
	}
}

func (m *Model) connections() tea.Cmd {
	m.connmanager.SetActive(true)
	m.connmanager.AllowCancel()
	m.connmanager.SetSize(m.width, m.height)
	return m.connmanager.Init()
}

// External reads run in the cancellable connection command, never in Update.
func browserDSN(profile config.Connection) (string, error) {
	if profile.HasSecretRef() {
		return "", profile.Validate()
	}
	return profile.ResolveDSN()
}

func (m *Model) openProfile(profile config.Connection) tea.Cmd {
	dsn, err := browserDSN(profile)
	if err != nil || dsn == "" && !profile.HasSecretRef() {
		cmd := m.connections()
		if err != nil {
			m.connmanager.SetError(err.Error())
		} else {
			m.connmanager.SetError("The selected profile is unavailable")
		}
		return cmd
	}
	return m.openTarget(dsn, profile.SSH, &profile, nil)
}

func (m *Model) openConnection(dsn string, ssh *sshtunnel.Config) tea.Cmd {
	if dsn == "" && m.secretProfile != nil {
		// A duplicate retains the selected reference and route, even when
		// the active selection in config has changed since opening the tab.
		profile := *m.secretProfile
		profile.Production = m.production
		return m.openProfile(profile)
	}
	return m.openTarget(dsn, ssh, nil, nil)
}

func (m *Model) openTarget(dsn string, ssh *sshtunnel.Config, profile *config.Connection, restore *savedTab) tea.Cmd {
	// Reuse the empty startup slot, but keep live databases and drafts open.
	if !m.hasTarget() {
		m.workspace.close()
		m.tabs = slices.Delete(m.tabs, m.current, m.current+1)
	}
	m.addWorkspaceFor(dsn, ssh, profile)
	m.restoreSecret = restore
	return m.connectCmd()
}

func (m *Model) activate(index int) {
	if index < 0 || index >= len(m.tabs) {
		return
	}
	m.stopMotion()
	m.current, m.workspace = index, m.tabs[index]
	m.unread = false
	m.drag = noDivider
	m.snapLayout()
}

func (m *Model) closeCurrent() {
	if len(m.tabs) < 2 {
		return
	}
	m.workspace.close()
	m.tabs = slices.Delete(m.tabs, m.current, m.current+1)
	m.activate(min(m.current, len(m.tabs)-1))
}

func (m *Model) restyle() {
	m.connmanager.Restyle()
	for _, w := range m.tabs {
		w.sidebar.Restyle()
		w.tableview.Restyle()
	}
}

func (w *workspace) title() string {
	if w.pool == nil {
		if w.profileName != "" {
			return render.Cell(w.profileName)
		}
		return "Connection"
	}
	label := w.pool.Database()
	if name := w.tableview.TableName(); name != "" {
		label += " / " + w.tableview.Schema() + "." + name
	}
	return render.Cell(label)
}

func (m *Model) move(direction string) tea.Cmd {
	switch direction {
	case "h", "left":
		m.focus(panelSidebar)
	case "l", "right", "k", "up":
		m.focus(panelMain)
	case "j", "down":
		m.showQuery = true
		m.focus(panelQuery)
	}
	return m.transition()
}

func (m *Model) toggleExplorer() tea.Cmd {
	if m.width < 68 {
		return nil
	}
	m.zoomed = false
	if m.hideExplorer {
		m.focus(panelSidebar)
	} else {
		m.focus(panelMain)
		m.hideExplorer = true
	}
	return m.transition()
}

func (m *Model) toggleZoom() tea.Cmd {
	if m.activePanel == panelQuery {
		m.queryeditor.SetFocusMode(false)
		m.fullQuery = !m.fullQuery
	} else {
		m.zoomed = !m.zoomed
		if m.activePanel == panelSidebar {
			m.snapLayout()
			return nil
		}
	}
	return m.transition()
}

func (m *Model) resetSplits() tea.Cmd {
	m.queryeditor.SetFocusMode(false)
	m.customWidth, m.customHeight = 0, 0
	m.panes.Explorer, m.panes.SQL, m.panes.EditorPercent = 0, 0, 0
	m.split.fraction = 0.5
	return m.transition()
}
