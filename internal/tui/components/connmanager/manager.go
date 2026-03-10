package connmanager

import (
	"fmt"
	"strconv"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/list"
	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"
	"charm.land/lipgloss/v2"
	"github.com/lealencar/lazydb/internal/config"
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

func (i connItem) Title() string       { return i.conn.Name }
func (i connItem) Description() string { return fmt.Sprintf("%s@%s:%d/%s", i.conn.Username, i.conn.Host, i.conn.Port, i.conn.Database) }
func (i connItem) FilterValue() string { return i.conn.Name }

// formData holds heap-allocated values that huh form fields bind to.
// This survives Bubble Tea's value-receiver copies of Model.
type formData struct {
	conn    config.Connection
	portStr string
}

// Model is the connection manager component.
type Model struct {
	cfg    *config.Config
	list   list.Model
	form   *huh.Form
	data   *formData
	view   view
	active bool
	width  int
	height int
	err    string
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
	l := list.New(items, delegate, 60, 15)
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

func (m *Model) buildForm() {
	m.data = &formData{
		conn: config.Connection{
			Host:    "localhost",
			Port:    5432,
			SSLMode: "disable",
		},
		portStr: "5432",
	}
	m.err = ""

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
	)
}

// SetActive shows or hides the connection manager.
func (m *Model) SetActive(active bool) {
	m.active = active
	if active {
		m.view = viewList
		m.list = m.buildList()
		m.err = ""
	}
}

// Active returns whether the connection manager is currently shown.
func (m Model) Active() bool {
	return m.active
}

// SetSize updates the dimensions available for rendering.
func (m *Model) SetSize(w, h int) {
	m.width = w
	m.height = h
	m.list.SetSize(w-4, h-4)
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

func (m Model) updateList(msg tea.Msg) (Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		switch msg.String() {
		case "a":
			m.view = viewForm
			m.buildForm()
			return m, m.form.Init()

		case "enter":
			if item, ok := m.list.SelectedItem().(connItem); ok {
				m.active = false
				return m, func() tea.Msg {
					return ConnectionSelectedMsg{Conn: item.conn}
				}
			}

		case "d":
			idx := m.list.Index()
			if idx >= 0 && idx < len(m.cfg.Connections) {
				m.cfg.RemoveConnection(idx)
				_ = config.Save(m.cfg)
				m.list = m.buildList()
			}
			return m, nil

		case "esc":
			if len(m.cfg.Connections) > 0 {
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
		m.cfg.AddConnection(conn)
		_ = config.Save(m.cfg)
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

	titleStyle := lipgloss.NewStyle().
		Bold(true).
		Foreground(lipgloss.Color("#7C3AED")).
		MarginBottom(1)

	containerStyle := lipgloss.NewStyle().
		BorderStyle(lipgloss.RoundedBorder()).
		BorderForeground(lipgloss.Color("#7C3AED")).
		Padding(1, 2)

	var content string
	switch m.view {
	case viewList:
		if len(m.cfg.Connections) == 0 {
			content = titleStyle.Render("No connections yet") + "\n\n" +
				"Press " + lipgloss.NewStyle().Bold(true).Render("a") + " to add a new connection."
		} else {
			content = m.list.View()
		}

	case viewForm:
		header := titleStyle.Render("New Connection")
		formView := m.form.View()
		content = header + "\n" + formView
		if m.err != "" {
			errStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("#EF4444"))
			content += "\n" + errStyle.Render("Error: "+m.err)
		}
	}

	return containerStyle.Render(content)
}
