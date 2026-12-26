package tui

import (
	"context"
	"fmt"
	"slices"

	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/lealencar/lazydb/internal/render"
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
	if event, ok := msg.(tabMsg); ok {
		if event.tab.session.Err() != nil {
			if r, ok := event.msg.(response); ok {
				if c, ok := r.msg.(connectionMsg); ok && c.pool != nil {
					c.pool.Close()
				}
			}
			return m, nil
		}
		owner := m
		owner.workspace = event.tab
		if r, ok := event.msg.(response); ok && event.tab != m.workspace && r.owner.Err() == nil {
			event.tab.unread = true
		}
		return m, bind(event.tab, owner.process(event.msg))
	}
	if paste, ok := msg.(tea.PasteMsg); ok && (m.picker != nil || m.confirming || m.prefix) {
		if m.picker != nil {
			m.picker.filter += render.Cell(paste.Content)
			m.picker.row = 0
		}
		return m, nil
	}
	if key, ok := msg.(tea.KeyPressMsg); ok && !m.connmanager.Active() && !m.showHelp {
		if key.String() == "ctrl+c" {
			return m, tea.Quit
		}
		if cmd, handled := m.workspaceKey(key); handled {
			return m, bind(m.workspace, cmd)
		}
	}
	if mouse, ok := msg.(tea.MouseMsg); ok && m.mouseEnabled && !m.showHelp && !m.connmanager.Active() {
		cmd := m.mouse(mouse)
		return m, bind(m.workspace, cmd)
	}
	cmd := m.process(msg)
	return m, bind(m.workspace, cmd)
}

func (m *Model) addWorkspace(dsn string) {
	ctx, cancel := context.WithCancel(context.Background())
	w := &workspace{dsn: dsn, session: ctx, cancelSession: cancel, sidebar: sidebar.New(), tableview: tableview.New(), queryeditor: queryeditor.New(), statusbar: statusbar.New()}
	if dsn != "" {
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

func (m *Model) openConnection(dsn string) tea.Cmd {
	// Reuse the empty startup slot, but keep live databases and drafts open.
	if m.dsn == "" {
		m.workspace.close()
		m.tabs = slices.Delete(m.tabs, m.current, m.current+1)
	}
	m.addWorkspace(dsn)
	return connectCmd(m.session, dsn)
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
	for _, w := range m.tabs {
		w.tableview.Restyle()
	}
}

func (w *workspace) title() string {
	if w.pool == nil {
		return "Connection"
	}
	label := w.pool.Database()
	if name := w.tableview.TableName(); name != "" {
		label += " / " + name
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
	return lipgloss.NewStyle().Foreground(c).Render(dot)
}

type tabHit struct{ start, end, index int }

func (m Model) workspaceBar() (string, []tabHit) {
	t := theme.Active
	left := lipgloss.NewStyle().Background(t.Primary).Foreground(t.Bg).Bold(true).Render(" lazydb ") + " "
	var hits []tabHit
	// Keep the active tab in view and leave room for the switcher shortcut.
	space := max(9, m.width-24)
	count := min(len(m.tabs), max(1, space/17))
	start := min(max(0, m.current-count/2), len(m.tabs)-count)
	for i := start; i < start+count; i++ {
		w := m.tabs[i]
		x := ansi.StringWidth(left)
		label := fmt.Sprintf(" %d %s ", i+1, ansi.Truncate(w.title(), min(22, max(3, space/count-6)), "…"))
		if i == m.current {
			label = lipgloss.NewStyle().Background(t.Selected).Foreground(t.Fg).Bold(true).Render(label)
		} else {
			label = components.Muted(label)
		}
		indicator := w.indicator()
		if i != m.current && !w.unread && w.pool != nil && !w.statusbar.Failed() && w.cancelQuery == nil {
			indicator = components.Muted("○")
		}
		left += indicator + label
		hits = append(hits, tabHit{x, ansi.StringWidth(left), i})
		left += " "
	}
	x := ansi.StringWidth(left)
	left += components.Title(" + ")
	hits = append(hits, tabHit{x, x + 3, -1})
	right := components.Title("^K") + " Jump "
	status := m.statusbar.View()
	if ansi.StringWidth(left+status+right)+5 <= m.width {
		right = status + "   " + right
	}
	if detail := m.statusbar.Connection(); detail != "" && ansi.StringWidth(left+detail+right)+5 <= m.width {
		right = components.Muted(detail) + "   " + right
	}
	return components.Across(m.width, left, right), hits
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
