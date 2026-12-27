package tui

import (
	"context"
	"fmt"
	"slices"
	"time"

	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/history"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/sshtunnel"
	"github.com/lealencar/lazydb/internal/theme"
	"github.com/lealencar/lazydb/internal/tui/components"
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
		case response, animTickMsg, spinner.TickMsg, sidebar.TableSelectedMsg,
			tableview.RequestPageMsg, tableview.RefreshMsg, tableview.FollowMsg,
			tableview.CopiedMsg, tableview.CopyErrMsg, queryeditor.ExecuteQueryMsg:
			return tabMsg{tab, msg}
		}
		return msg
	}
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	cmd := m.dispatch(msg)
	// Appended batches keep the same result. Errors and replacement pages
	// invalidate a draft, even if the next result has identical labels.
	if m.columns != nil {
		if g := m.columnGrid(); g == nil || g.Data != m.columns.source {
			m.columns = nil
		}
	}
	return m, tea.Batch(cmd, bind(m.workspace, m.syncPreview()))
}

func (m *Model) dispatch(msg tea.Msg) tea.Cmd {
	if event, ok := msg.(tabMsg); ok {
		if event.tab.session.Err() != nil {
			if r, ok := event.msg.(response); ok {
				if c, ok := r.msg.(connectionMsg); ok && c.pool != nil {
					c.pool.Close()
				}
			}
			return nil
		}
		owner := *m
		owner.workspace = event.tab
		if r, ok := event.msg.(response); ok && event.tab != m.workspace && r.owner.Err() == nil {
			if _, preview := r.msg.(relatedMsg); !preview {
				event.tab.unread = true
			}
		}
		return bind(event.tab, owner.process(event.msg))
	}
	if m.dialog != nil && !m.connmanager.Active() && !m.showHelp {
		switch msg.(type) {
		case tea.KeyMsg, tea.PasteMsg, tea.MouseMsg:
			return bind(m.workspace, m.dialogInput(msg))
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
	if paste, ok := msg.(tea.PasteMsg); ok && (m.picker != nil || m.confirming || m.prefix) {
		if m.picker != nil {
			return bind(m.workspace, m.filterPicker(m.picker.filter+render.Cell(paste.Content)))
		}
		return nil
	}
	if key, ok := msg.(tea.KeyPressMsg); ok && !m.connmanager.Active() && !m.showHelp {
		if key.String() == "ctrl+c" {
			return tea.Quit
		}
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
	m.addWorkspaceWithSSH(dsn, nil)
}

func (m *Model) addWorkspaceWithSSH(dsn string, ssh *sshtunnel.Config) {
	ctx, cancel := context.WithCancel(context.Background())
	w := &workspace{dsn: dsn, ssh: ssh, session: ctx, cancelSession: cancel, sidebar: sidebar.New(), tableview: tableview.New(), queryeditor: queryeditor.New(), statusbar: statusbar.New()}
	w.skipCount = m.cfg.SkipCount
	if dsn != "" {
		for _, profile := range m.cfg.Connections {
			if profile.Production && profile.DSN() == dsn {
				w.production = true
				break
			}
		}
		// Duplicating a tab must preserve the guard even after profile removal.
		for _, existing := range m.tabs {
			if existing.dsn == dsn {
				w.production = w.production || existing.production
				w.keyring = w.keyring || existing.keyring
			}
		}
		if m.cfg.History {
			if path, err := config.Path(); err == nil {
				target := dsn
				if ssh != nil {
					target = "ssh:" + ssh.User + "@" + ssh.Address() + "\x00" + dsn
				}
				w.queries = history.New(path, target)
			}
		}
		w.statusbar.SetStatus("connecting…")
	}
	m.tabs = append(m.tabs, w)
	m.workspace, m.current = w, len(m.tabs)-1
	m.startBrowser()
	m.snapLayout()
}

func (m *Model) connections() tea.Cmd {
	m.connmanager.SetActive(true)
	m.connmanager.AllowCancel()
	m.connmanager.SetSize(m.width, m.height)
	return m.connmanager.Init()
}

func (m *Model) applyProfile(profile config.Connection) {
	m.production = m.production || profile.Production
	m.keyring = m.keyring || profile.Keyring != ""
}

func (m *Model) openProfile(profile config.Connection) tea.Cmd {
	dsn, err := profile.ResolveDSN()
	if err != nil || dsn == "" {
		cmd := m.connections()
		if err != nil {
			m.connmanager.SetError(err.Error())
		} else {
			m.connmanager.SetError("The selected profile is unavailable")
		}
		return cmd
	}
	cmd := m.openConnection(dsn, profile.SSH)
	m.applyProfile(profile)
	return cmd
}

type connectionMsg struct {
	pool    db.Backend
	latency time.Duration
	err     error
}

func connectCmd(owner context.Context, dsn string, ssh *sshtunnel.Config) tea.Cmd {
	return request(owner, 15*time.Second, func(ctx context.Context) tea.Msg {
		start := time.Now()
		pool, err := db.OpenWithSSH(ctx, dsn, false, ssh)
		if ssh != nil && err == nil {
			// The program can quit before Bubble Tea delivers this reply.
			context.AfterFunc(owner, pool.Close)
		}
		return connectionMsg{pool, time.Since(start), err}
	})
}

func (m *Model) openConnection(dsn string, ssh *sshtunnel.Config) tea.Cmd {
	// Reuse the empty startup slot, but keep live databases and drafts open.
	if m.dsn == "" {
		m.workspace.close()
		m.tabs = slices.Delete(m.tabs, m.current, m.current+1)
	}
	m.addWorkspaceWithSSH(dsn, ssh)
	return connectCmd(m.session, dsn, ssh)
}

func (m *Model) activate(index int) {
	if index < 0 || index >= len(m.tabs) {
		return
	}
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
		return "Connection"
	}
	label := w.pool.Database()
	if name := w.tableview.TableName(); name != "" {
		label += " / " + w.tableview.Schema() + "." + name
	}
	return render.Cell(label)
}

func (w *workspace) indicator() string {
	t := theme.Active
	dot, c := "●", t.Success
	switch {
	case w.cancelQuery != nil:
		dot, c = "◌", t.Warning
	case w.statusbar.Failed():
		dot, c = "!", t.Error
	case w.pool == nil:
		dot, c = "○", t.Muted
	case w.unread:
		dot, c = "◆", t.Secondary
	}
	return lipgloss.NewStyle().Foreground(c).Render(theme.Symbol(dot, "*"))
}

type tabHit struct{ start, end, index int }

func (m Model) workspaceBar() (string, []tabHit) {
	t := theme.Active
	left := components.Title(theme.Symbol(" ▞ lazydb  ", " lazydb  "))
	if m.production {
		left = lipgloss.NewStyle().Foreground(t.Error).Bold(true).Render(" PROD  ")
	}
	if len(m.tabs) == 1 {
		left += m.indicator() + "  "
		room := m.width - ansi.StringWidth(left) - 5
		left += m.breadcrumbs(room)
		x := ansi.StringWidth(left) + 1
		left += " " + components.Title(" + ")
		right := m.statusbar.View()
		if m.pool != nil {
			engine := config.Connection{Driver: m.pool.Driver()}.Engine().Name
			if m.dsn == db.DemoDSN {
				engine += "   READ ONLY"
			}
			if right == "" {
				right = components.Muted(engine)
			} else if ansi.StringWidth(left+right+engine)+6 <= m.width {
				right += "   " + components.Muted(engine)
			}
		}
		return components.Surface(m.width, 1, t.Bar, components.Across(m.width-1, left, right)), []tabHit{{x, x + 3, -1}}
	}
	var hits []tabHit
	// Keep the active tab in view and leave room for the switcher shortcut.
	space := max(9, m.width-ansi.StringWidth(left)-16)
	count := min(len(m.tabs), max(1, space/17))
	start := min(max(0, m.current-count/2), len(m.tabs)-count)
	for i := start; i < start+count; i++ {
		w := m.tabs[i]
		x := ansi.StringWidth(left)
		label := fmt.Sprintf(" %d %s ", i+1, w.breadcrumbs(min(22, max(3, space/count-6))))
		if i == m.current {
			label = lipgloss.NewStyle().Background(t.Selected).Foreground(t.Fg).Bold(theme.Bold).Render(label)
		} else {
			label = components.Muted(label)
		}
		indicator := w.indicator()
		if i != m.current && !w.unread && w.pool != nil && !w.statusbar.Failed() && w.cancelQuery == nil {
			indicator = components.Muted(theme.Symbol("○", "-"))
		}
		left += indicator + label
		hits = append(hits, tabHit{x, ansi.StringWidth(left), i})
		left += " "
	}
	x := ansi.StringWidth(left)
	left += components.Title(" + ")
	hits = append(hits, tabHit{x, x + 3, -1})
	right := components.Title("^K") + " Palette "
	status := m.statusbar.View()
	if ansi.StringWidth(left+status+right)+5 <= m.width {
		right = status + "   " + right
	}
	if detail := m.statusbar.Connection(); detail != "" && ansi.StringWidth(left+detail+right)+5 <= m.width {
		right = components.Muted(detail) + "   " + right
	}
	return components.Surface(m.width, 1, t.Bar, components.Across(m.width, left, right)), hits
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
