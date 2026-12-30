package connmanager

import (
	"fmt"
	"strings"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/list"
	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"
	"charm.land/lipgloss/v2"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/theme"
	"github.com/lealencar/lazydb/internal/tui/components"
)

// view represents which screen the connection manager is showing.
type view int

const (
	viewList view = iota
	viewForm
	viewOnePassword
)

// ConnectionSelectedMsg is emitted when the user selects an existing connection.
type ConnectionSelectedMsg struct {
	Conn config.Connection
}

// ConnectionSavedMsg is emitted when the user saves a new connection.
type ConnectionSavedMsg struct {
	Conn config.Connection
}

// DemoMsg opens the sample database without creating a saved profile.
type DemoMsg struct{}

// CancelledMsg is emitted when the user cancels out of the connection manager.
type CancelledMsg struct{}

// connItem implements list.Item for displaying connections in a list.
type connItem struct {
	conn   config.Connection
	client string
}

func (i connItem) Title() string {
	title := i.FilterValue()
	if i.conn.SSH != nil {
		title = "SSH  " + title
	}
	if i.conn.Production {
		title = "PROD  " + title
	}
	return title
}
func (i connItem) Description() string {
	c := i.conn
	if c.HasSecretRef() {
		return "Secret reference"
	}
	if c.Keyring != "" {
		return "OS keyring"
	}
	if c.Env != "" {
		return render.Cell("Environment  ·  $" + c.Env)
	}
	target := c.Database
	if c.Driver != "sqlite" {
		target = fmt.Sprintf("%s:%d/%s", c.Host, c.Port, c.Database)
	}
	return render.Cell(c.Engine().Name + "  ·  " + target)
}
func (i connItem) FilterValue() string {
	if i.client != "" {
		return render.Cell(i.client + " / " + i.conn.Name)
	}
	return render.Cell(i.conn.Name)
}

// Model is the connection manager component.
type Model struct {
	cfg           *config.Config
	list          list.Model
	form          *huh.Form
	data          *formData
	op            *opPicker
	view          view
	active        bool
	width         int
	height        int
	err           string
	confirmDelete bool
	canCancel     bool
}

// New creates a new connection manager model.
func New(cfg *config.Config) Model {
	m := Model{
		cfg:  cfg,
		view: viewList,
	}
	m.list = m.buildList()
	return m
}

func (m *Model) buildList() list.Model {
	items := make([]list.Item, len(m.cfg.Connections))
	for i, c := range m.cfg.Connections {
		items[i] = connItem{conn: c, client: m.cfg.ClientForProfile(c.Name)}
	}

	l := list.New(items, list.NewDefaultDelegate(), m.innerWidth(), m.innerHeight())
	styleList(&l)
	l.Title = "Connections  ^E clients  H Home  ^T health"
	l.SetShowStatusBar(false)
	l.AdditionalShortHelpKeys = func() []key.Binding {
		return []key.Binding{
			key.NewBinding(key.WithKeys("a"), key.WithHelp("a", "add new")),
			key.NewBinding(key.WithKeys("d"), key.WithHelp("d", "delete")),
			key.NewBinding(key.WithKeys("s"), key.WithHelp("s", "demo")),
			key.NewBinding(key.WithKeys("esc"), key.WithHelp("esc", "cancel")),
		}
	}

	return l
}

func styleList(l *list.Model) {
	t := theme.Active
	d := list.NewDefaultDelegate()
	d.Styles.NormalTitle = d.Styles.NormalTitle.Foreground(t.Fg)
	d.Styles.NormalDesc = d.Styles.NormalDesc.Foreground(t.Muted)
	d.Styles.SelectedTitle = d.Styles.SelectedTitle.BorderForeground(t.Primary).Foreground(t.Primary).Bold(theme.Bold)
	d.Styles.SelectedDesc = d.Styles.SelectedDesc.BorderForeground(t.Primary).Foreground(t.Fg)
	if !theme.Icons {
		d.Styles.SelectedTitle = d.Styles.SelectedTitle.BorderStyle(lipgloss.Border{Left: ">"})
		d.Styles.SelectedDesc = d.Styles.SelectedDesc.BorderStyle(lipgloss.Border{Left: "|"})
	}
	d.Styles.DimmedTitle = d.Styles.NormalDesc
	d.Styles.DimmedDesc = d.Styles.NormalDesc
	l.SetDelegate(d)
	l.Styles.Title = lipgloss.NewStyle().Foreground(t.Primary).Bold(theme.Bold)
	l.Styles.NoItems = l.Styles.NoItems.Foreground(t.Muted)
	l.Help.Styles.ShortKey = lipgloss.NewStyle().Foreground(t.Primary).Bold(theme.Bold)
	l.Help.Styles.ShortDesc = lipgloss.NewStyle().Foreground(t.Muted)
	components.StyleFilter(&l.FilterInput)
}

func (m *Model) Restyle() { styleList(&m.list) }

func (m Model) innerWidth() int {
	if m.width == 0 {
		return 60
	}
	return min(68, max(1, m.width-4))
}

func (m Model) innerHeight() int {
	if m.height == 0 {
		return 15
	}
	return min(26, max(1, m.height-5))
}

// SetActive shows or hides the connection manager.
func (m *Model) SetActive(active bool) {
	if m.op != nil {
		m.op.stop()
		m.op = nil
	}
	m.active = active
	m.form, m.data = nil, nil
	m.confirmDelete = false
	if active {
		m.view = viewList
		m.list = m.buildList()
		m.err = ""
	}
}

// AllowCancel lets a temporary connection return to its session with no saved profiles.
func (m *Model) AllowCancel() { m.canCancel = true }

// SetError displays a connection failure after reopening the manager.
func (m *Model) SetError(message string) { m.err = message }

// Active returns whether the connection manager is currently shown.
func (m Model) Active() bool {
	return m.active
}

// Leave editing shortcuts to the connection form and list filter.
func (m Model) CanManageClients() bool {
	return m.active && m.view == viewList && !m.confirmDelete && !m.list.SettingFilter()
}

func (m Model) SelectedProfile() string {
	item, _ := m.list.SelectedItem().(connItem)
	return item.conn.Name
}

// Highlight moves the cursor in the unfiltered Connections list. Only
// explicit confirmation there changes the active profile.
func (m *Model) Highlight(index int) { m.list.Select(index) }

func (m *Model) RefreshClients() {
	index := m.list.GlobalIndex()
	m.list = m.buildList()
	m.list.Select(max(0, index))
}

// SetSize updates the dimensions available for rendering.
func (m *Model) SetSize(w, h int) {
	m.width = w
	m.height = h
	m.list.SetSize(m.innerWidth(), m.innerHeight())
	if m.form != nil {
		m.resizeForm()
	}
}

// Init implements tea.Model.
func (m Model) Init() tea.Cmd {
	return nil
}

// Update implements tea.Model.
func (m Model) Update(msg tea.Msg) (Model, tea.Cmd) {
	if !m.active {
		return m, nil
	}

	switch m.view {
	case viewList:
		return m.updateList(msg)
	case viewForm:
		return m.updateForm(msg)
	case viewOnePassword:
		return m.updateOnePassword(msg)
	}
	return m, nil
}

func (m *Model) canConnect(c config.Connection) bool {
	if m.cfg.ClientForProfile(c.Name) != "" || c.HasSecretRef() {
		if _, err := m.cfg.Find(c.Name); err != nil || c.Validate() != nil {
			m.err = "Ambiguous or invalid profile"
			return false
		}
	}
	if c.Keyring == "" && c.Env != "" && strings.TrimSpace(c.DSN()) == "" {
		m.err = "Set this variable to connect"
		return false
	}
	return true
}

func (m Model) updateList(msg tea.Msg) (Model, tea.Cmd) {
	if len(m.cfg.Connections) > 0 && m.list.SettingFilter() {
		var cmd tea.Cmd
		m.list, cmd = m.list.Update(msg)
		return m, cmd
	}
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		m.err = ""
		if m.confirmDelete {
			m.confirmDelete = false
			if msg.String() == "y" {
				if err := m.cfg.DeleteProfile(m.list.GlobalIndex()); err != nil {
					m.err = err.Error()
				}
				m.list = m.buildList()
			}
			return m, nil
		}
		switch msg.String() {
		case "a":
			m.data = nil
			m.err = ""
			m.view = viewForm
			m.buildForm()
			return m, m.form.Init()

		case "s":
			m.active = false
			return m, func() tea.Msg { return DemoMsg{} }

		case "q":
			return m, tea.Quit

		case "enter":
			if item, ok := m.list.SelectedItem().(connItem); ok {
				if !m.canConnect(item.conn) {
					return m, nil
				}
				m.cfg.ActiveConnIndex = m.list.GlobalIndex()
				m.active = false
				return m, func() tea.Msg {
					return ConnectionSelectedMsg{Conn: item.conn}
				}
			}

		case "d":
			_, m.confirmDelete = m.list.SelectedItem().(connItem)
			return m, nil

		case "esc":
			if !m.list.IsFiltered() && (len(m.cfg.Connections) > 0 || m.canCancel) {
				m.active = false
				return m, func() tea.Msg {
					return CancelledMsg{}
				}
			}
		}
	}

	if len(m.cfg.Connections) == 0 {
		return m, nil
	}
	var cmd tea.Cmd
	m.list, cmd = m.list.Update(msg)
	return m, cmd
}

func (m Model) landing(width int) string {
	keyStyle := lipgloss.NewStyle().Bold(theme.Bold).Foreground(theme.Active.Primary).Width(5)
	row := func(key, label string) string { return keyStyle.Render(key) + label }
	lines := []string{components.Title("lazydb") + components.Muted("   SQL workspace"), ""}
	if n := len(m.cfg.Clients); n > 0 {
		label := fmt.Sprintf("%d clients · lazydb clients", n)
		if n == 1 {
			label = "Client  " + render.Cell(m.cfg.Clients[0].Name)
		}
		lines = append(lines, components.Title(label), components.Muted("Set profiles in config.json"), "")
	} else if width >= 46 && (m.height == 0 || m.height >= 16) {
		lines = append(lines,
			components.Muted("PostgreSQL · SQLite · MySQL · CockroachDB"),
			components.Muted("MariaDB · SQL Server · Oracle · ClickHouse"), "")
	}
	lines = append(lines, row("a", "Add a connection"), row("^E", "Manage clients"), row("s", "Explore sample data"), row("H", "Home"))
	if m.canCancel {
		lines = append(lines, row("esc", "Back to session"))
	}
	lines = append(lines, row("q", "Quit"))
	if width >= 46 && (m.height == 0 || m.height >= 16) {
		return lipgloss.NewStyle().Padding(1, 2).Render(strings.Join(lines, "\n"))
	}
	return strings.Join(lines, "\n")
}

// View implements tea.Model.
func (m Model) View() string {
	if !m.active {
		return ""
	}

	w := m.innerWidth()
	var content string
	switch m.view {
	case viewList:
		if len(m.cfg.Connections) == 0 {
			w = min(w, 46)
			content = m.landing(w)
		} else if m.confirmDelete {
			item := m.list.SelectedItem().(connItem)
			title := "Delete saved connection?"
			if item.conn.Keyring != "" {
				title = "Delete profile and keyring entry?"
				if w < len(title) {
					title = "Delete profile and\nkeyring entry?"
				}
			}
			content = components.Title(title) + "\n\n" + item.Title() + "\n\ny delete   esc cancel"
		} else {
			if w < 44 {
				m.list.Title = "^E clients ^T health H Home"
			}
			content = m.list.View()
		}
	case viewForm:
		content = components.Title("New connection") + "  " + components.Muted("esc cancel") + "\n" + m.form.View()
	case viewOnePassword:
		content = m.op.view(w, m.innerHeight(), m.data.name)
	}
	if m.err != "" {
		content += "\n" + lipgloss.NewStyle().Foreground(theme.Active.Error).Render("Error: "+render.Cell(m.err))
	}
	h := lipgloss.Height(content) + 2
	if m.height > 0 {
		h = min(h, m.height)
	}
	panel := components.Panel(w+4, h, true, content)
	width, height := max(w+4, m.width), max(h, m.height)
	return components.Surface(width, height, theme.Active.Bg, lipgloss.Place(width, height, lipgloss.Center, lipgloss.Center, panel))
}
