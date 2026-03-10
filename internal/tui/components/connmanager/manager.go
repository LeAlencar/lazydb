package connmanager

import (
	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"
	"github.com/lealencar/lazydb/internal/config"
)

// ConnectionSavedMsg is emitted when the user saves a new connection.
type ConnectionSavedMsg struct {
	Conn config.Connection
}

// Model is the connection manager component using a huh form.
type Model struct {
	form   *huh.Form
	cfg    *config.Config
	conn   config.Connection
	active bool
}

// New creates a new connection manager model.
func New(cfg *config.Config) Model {
	conn := config.Connection{
		Host:    "localhost",
		Port:    5432,
		SSLMode: "disable",
	}
	form := buildForm(&conn)
	return Model{
		form: form,
		cfg:  cfg,
		conn: conn,
	}
}

func buildForm(conn *config.Connection) *huh.Form {
	return huh.NewForm(
		huh.NewGroup(
			huh.NewInput().
				Title("Connection Name").
				Value(&conn.Name).
				Placeholder("my-local-db"),

			huh.NewInput().
				Title("Host").
				Value(&conn.Host).
				Placeholder("localhost"),

			huh.NewInput().
				Title("Database").
				Value(&conn.Database).
				Placeholder("postgres"),

			huh.NewInput().
				Title("Username").
				Value(&conn.Username).
				Placeholder("postgres"),

			huh.NewInput().
				Title("Password").
				Value(&conn.Password).
				EchoMode(huh.EchoModePassword),

			huh.NewSelect[string]().
				Title("SSL Mode").
				Options(
					huh.NewOption("Disable", "disable"),
					huh.NewOption("Require", "require"),
					huh.NewOption("Verify Full", "verify-full"),
				).
				Value(&conn.SSLMode),
		),
	)
}

// Init implements tea.Model.
func (m Model) Init() tea.Cmd {
	return m.form.Init()
}

// Update implements tea.Model.
func (m Model) Update(msg tea.Msg) (Model, tea.Cmd) {
	form, cmd := m.form.Update(msg)
	if f, ok := form.(*huh.Form); ok {
		m.form = f
	}
	if m.form.State == huh.StateCompleted {
		return m, func() tea.Msg {
			return ConnectionSavedMsg{Conn: m.conn}
		}
	}
	return m, cmd
}

// View implements tea.Model.
func (m Model) View() string {
	return m.form.View()
}
