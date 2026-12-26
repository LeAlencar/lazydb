package connmanager

import (
	"fmt"
	"slices"
	"strconv"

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
)

// ConnectionSelectedMsg is emitted when the user selects an existing connection.
type ConnectionSelectedMsg struct {
	Conn config.Connection
}

// ConnectionSavedMsg is emitted when the user saves a new connection.
type ConnectionSavedMsg struct {
	Conn config.Connection
}

// CancelledMsg is emitted when the user cancels out of the connection manager.
type CancelledMsg struct{}

// connItem implements list.Item for displaying connections in a list.
type connItem struct {
	conn config.Connection
}

func (i connItem) Title() string { return render.Cell(i.conn.Name) }
func (i connItem) Description() string {
	return render.Cell(fmt.Sprintf("%s@%s:%d/%s", i.conn.Username, i.conn.Host, i.conn.Port, i.conn.Database))
}
func (i connItem) FilterValue() string { return render.Cell(i.conn.Name) }

// formData holds heap-allocated values that huh form fields bind to.
// This survives Bubble Tea's value-receiver copies of Model.
type formData struct {
	conn    config.Connection
	portStr string
}

// Model is the connection manager component.
type Model struct {
	cfg           *config.Config
	list          list.Model
	form          *huh.Form
	data          *formData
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
		items[i] = connItem{conn: c}
	}

	delegate := list.NewDefaultDelegate()
	l := list.New(items, delegate, m.innerWidth(), m.innerHeight())
	l.Title = "Connections"
	l.SetShowStatusBar(false)
	l.AdditionalShortHelpKeys = func() []key.Binding {
		return []key.Binding{
			key.NewBinding(key.WithKeys("a"), key.WithHelp("a", "add new")),
			key.NewBinding(key.WithKeys("d"), key.WithHelp("d", "delete")),
			key.NewBinding(key.WithKeys("esc"), key.WithHelp("esc", "cancel")),
		}
	}

	return l
}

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

func (m *Model) buildForm() {
	if m.data == nil {
		m.data = &formData{
			conn: config.Connection{
				Host:    "localhost",
				Port:    5432,
				SSLMode: "disable",
			},
			portStr: "5432",
		}
	}

	m.form = huh.NewForm(
		huh.NewGroup(
			huh.NewInput().
				Title("Connection Name").
				Value(&m.data.conn.Name).
				Placeholder("my-local-db"),

			huh.NewInput().
				Title("Host").
				Value(&m.data.conn.Host).
				Placeholder("localhost"),

			huh.NewInput().
				Title("Port").
				Value(&m.data.portStr).
				Placeholder("5432"),

			huh.NewInput().
				Title("Database").
				Value(&m.data.conn.Database).
				Placeholder("postgres"),

			huh.NewInput().
				Title("Username").
				Value(&m.data.conn.Username).
				Placeholder("postgres"),

			huh.NewInput().
				Title("Password").
				Value(&m.data.conn.Password).
				EchoMode(huh.EchoModePassword),

			huh.NewSelect[string]().
				Title("SSL Mode").
				Options(
					huh.NewOption("Disable", "disable"),
					huh.NewOption("Require", "require"),
					huh.NewOption("Verify Full", "verify-full"),
				).
				Value(&m.data.conn.SSLMode),
		),
	).WithWidth(m.innerWidth()).WithHeight(m.innerHeight())
}

// SetActive shows or hides the connection manager.
func (m *Model) SetActive(active bool) {
	m.active = active
	m.confirmDelete = false
	if active {
		m.view = viewList
		m.list = m.buildList()
		m.err = ""
	}
}

// AllowCancel lets a temporary connection return to its session with no saved profiles.
func (m *Model) AllowCancel() { m.canCancel = true }

// Active returns whether the connection manager is currently shown.
func (m Model) Active() bool {
	return m.active
}

// SetSize updates the dimensions available for rendering.
func (m *Model) SetSize(w, h int) {
	m.width = w
	m.height = h
	m.list.SetSize(m.innerWidth(), m.innerHeight())
	if m.form != nil {
		m.form.WithWidth(m.innerWidth()).WithHeight(m.innerHeight())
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
	}
	return m, nil
}

// Commit only after the complete replacement has been saved.
func (m *Model) save(cfg config.Config) bool {
	if err := config.Save(&cfg); err != nil {
		m.err = err.Error()
		return false
	}
	*m.cfg = cfg
	m.err = ""
	return true
}

func (m Model) updateList(msg tea.Msg) (Model, tea.Cmd) {
	if m.list.SettingFilter() {
		var cmd tea.Cmd
		m.list, cmd = m.list.Update(msg)
		return m, cmd
	}
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		if m.confirmDelete {
			m.confirmDelete = false
			if msg.String() == "y" {
				cfg := *m.cfg
				cfg.Connections = slices.Clone(cfg.Connections)
				cfg.RemoveConnection(m.list.GlobalIndex())
				if m.save(cfg) {
					m.list = m.buildList()
				}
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

		case "enter":
			if item, ok := m.list.SelectedItem().(connItem); ok {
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

	var cmd tea.Cmd
	m.list, cmd = m.list.Update(msg)
	return m, cmd
}

func (m Model) updateForm(msg tea.Msg) (Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		if msg.String() == "esc" {
			m.view = viewList
			m.list = m.buildList()
			return m, nil
		}
	}

	form, cmd := m.form.Update(msg)
	if f, ok := form.(*huh.Form); ok {
		m.form = f
	}

	if m.form.State == huh.StateCompleted {
		port, err := strconv.Atoi(m.data.portStr)
		if err != nil {
			m.err = "invalid port number"
			m.view = viewForm
			m.buildForm()
			return m, m.form.Init()
		}
		m.data.conn.Port = port

		if err := m.data.conn.Validate(); err != nil {
			m.err = err.Error()
			m.view = viewForm
			m.buildForm()
			return m, m.form.Init()
		}

		conn := m.data.conn
		for _, c := range m.cfg.Connections {
			if c.Name == conn.Name {
				m.err = "connection name already exists"
				m.buildForm()
				return m, m.form.Init()
			}
		}
		cfg := *m.cfg
		cfg.Connections = slices.Clone(cfg.Connections)
		cfg.AddConnection(conn)
		if !m.save(cfg) {
			m.buildForm()
			return m, m.form.Init()
		}
		m.active = false

		return m, func() tea.Msg {
			return ConnectionSavedMsg{Conn: conn}
		}
	}

	if m.form.State == huh.StateAborted {
		m.view = viewList
		m.list = m.buildList()
		return m, nil
	}

	return m, cmd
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
			content = components.Title("lazydb") + "  " + components.Muted("PostgreSQL") + "\n\n" +
				"No connections yet\n\n" + components.Title("a") + "  Add a connection\n" +
				components.Title("q") + "  Quit"
			if m.canCancel {
				content += "\n" + components.Title("esc") + "  Back"
			}
		} else if m.confirmDelete {
			content = components.Title("Delete saved connection?") + "\n\n" + m.list.SelectedItem().(connItem).Title() + "\n\n" + "y  delete   ·   any other key to cancel"
		} else {
			content = m.list.View()
		}
	case viewForm:
		content = components.Title("New Connection") + "  " + components.Muted("esc back") + "\n" + m.form.View()
	}
	if m.err != "" {
		content += "\n" + lipgloss.NewStyle().Foreground(theme.Active.Error).Render(render.Cell(m.err))
	}
	h := lipgloss.Height(content) + 2
	if m.height > 0 {
		h = min(h, m.height)
	}
	panel := components.Panel(w+4, h, true, content)
	return lipgloss.Place(max(w+4, m.width), max(h, m.height), lipgloss.Center, lipgloss.Center, panel)
}
