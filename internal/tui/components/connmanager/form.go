package connmanager

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/theme"
)

const envProfile = "env"

// Every driver has its own inputs, so going back and switching engines
// cannot carry a password, port, or TLS setting into a different profile.
type formData struct {
	name, driver                  string
	file, env                     string
	servers                       map[string]*serverFields
	back                          bool
	selector, sqlite, environment *huh.Group
}

type serverFields struct {
	host, port, database, username, password, tls string
}

// Huh also validates inputs on blur. Let Shift+Tab leave an unfinished group.
func (d *formData) input(title string, value *string, validate func(string) error) *huh.Input {
	return huh.NewInput().Title(title).Value(value).Validate(func(s string) error {
		if d.back || validate == nil {
			return nil
		}
		return validate(s)
	})
}

func required(s string) error {
	if strings.TrimSpace(s) == "" {
		return errors.New("Required")
	}
	return nil
}

func portNumber(s string) (int, error) {
	port, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || port < 1 || port > 65535 {
		return 0, errors.New("Use a port from 1 to 65535")
	}
	return port, nil
}

func sqlitePath(file string) (string, error) {
	path, err := filepath.Abs(file)
	if err == nil {
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
			return path, nil
		}
	}
	return "", errors.New("Choose an existing file")
}

func (m *Model) buildForm() {
	if m.data == nil {
		m.data = &formData{servers: make(map[string]*serverFields)}
	}
	d := m.data
	var choices []huh.Option[string]
	var groups []*huh.Group
	for _, engine := range config.Engines {
		choices = append(choices, huh.NewOption(engine.Name, engine.ID))
		var group *huh.Group
		if engine.ID == "sqlite" {
			group = huh.NewGroup(d.input("SQLite file", &d.file, func(s string) error {
				_, err := sqlitePath(s)
				return err
			}).Description("The absolute path will be saved.").Placeholder("data.db"))
			d.sqlite = group
		} else {
			if d.servers[engine.ID] == nil {
				d.servers[engine.ID] = &serverFields{
					host: "localhost", port: strconv.Itoa(engine.Port), tls: "verify-full",
				}
			}
			group = d.serverGroup(engine)
		}
		groups = append(groups, group.WithHideFunc(func() bool { return d.driver != engine.ID }))
	}

	choices = append(choices, huh.NewOption("Environment variable", envProfile), huh.NewOption("1Password", opProfile))
	d.environment = huh.NewGroup(d.input("Environment variable", &d.env, func(s string) error {
		if err := (config.Connection{Name: d.name, Env: strings.TrimSpace(s)}).Validate(); err != nil {
			return errors.New("Enter a variable name")
		}
		return nil
	}).Description("Use a variable containing a URL. Only the name is saved.").
		Placeholder("DATABASE_URL")).WithHideFunc(func() bool { return d.driver != envProfile })
	groups = append(groups, d.environment)

	cfg := m.cfg
	d.selector = huh.NewGroup(
		d.input("Connection name", &d.name, func(s string) error { return validateName(cfg, s) }).Placeholder("local"),
		huh.NewSelect[string]().Title("Database engine or source").Options(choices...).Value(&d.driver),
	)
	m.form = huh.NewForm(append([]*huh.Group{d.selector}, groups...)...).WithTheme(formTheme())
	m.resizeForm()
}

func formTheme() huh.Theme {
	palette := theme.Active
	styles := huh.ThemeBase(palette.IsDark())
	for _, field := range []*huh.FieldStyles{&styles.Focused, &styles.Blurred} {
		field.Description = field.Description.Foreground(palette.Muted)
		field.TextInput.Placeholder = field.TextInput.Placeholder.Foreground(palette.Muted)
		field.ErrorMessage = field.ErrorMessage.Foreground(palette.Error)
		field.SelectedOption = field.SelectedOption.Foreground(palette.Primary)
		field.SelectSelector = field.SelectSelector.Foreground(palette.Primary)
	}
	styles.Focused.Base = styles.Focused.Base.BorderForeground(palette.Primary)
	styles.Focused.Title = styles.Focused.Title.Foreground(palette.Primary).Bold(theme.Bold)
	return huh.ThemeFunc(func(bool) *huh.Styles { return styles })
}

func (m *Model) resizeForm() {
	h := m.innerHeight()
	m.form.WithWidth(m.innerWidth()).WithHeight(min(20, h))
	m.data.selector.WithHeight(min(12, h))
	m.data.sqlite.WithHeight(min(5, h))
	m.data.environment.WithHeight(min(7, h))
}

func validateName(cfg *config.Config, name string) error {
	name = strings.TrimSpace(name)
	if config.ValidateConnectionName(name) != nil {
		return errors.New("Enter a connection name")
	}
	if cfg.IsClientAlias(name) {
		return errors.New("Name already in use by a client alias")
	}
	for _, c := range cfg.Connections {
		if c.Name == name {
			return errors.New("Name already in use")
		}
	}
	return nil
}

func (d *formData) serverGroup(engine config.Engine) *huh.Group {
	s := d.servers[engine.ID]
	database := "Database"
	var passwordCheck func(string) error
	if engine.ID == "oracle" {
		database = "Service name"
		passwordCheck = required
	}
	fields := []huh.Field{
		d.input(engine.Name+" host", &s.host, required),
		d.input("Port", &s.port, func(v string) error { _, err := portNumber(v); return err }),
		d.input(database, &s.database, required),
		d.input("Username", &s.username, required),
		d.input("Password", &s.password, passwordCheck).EchoMode(huh.EchoModePassword).
			Description("Server details and password are saved in the OS keyring."),
	}
	if engine.ID != "oracle" {
		fields = append(fields, huh.NewSelect[string]().Title("TLS").Options(
			huh.NewOption("Verify certificate and host", "verify-full"),
			huh.NewOption("Disabled", "disable"),
		).Value(&s.tls))
	}
	return huh.NewGroup(fields...)
}

func (d *formData) connection() (config.Connection, error) {
	c := config.Connection{Name: strings.TrimSpace(d.name)}
	switch d.driver {
	case envProfile:
		c.Env = strings.TrimSpace(d.env)
	case "sqlite":
		path, err := sqlitePath(d.file)
		if err != nil {
			return config.Connection{}, err
		}
		c.Driver, c.Database = d.driver, path
	default:
		s := d.servers[d.driver]
		if s == nil {
			return config.Connection{}, errors.New("Select a database engine")
		}
		port, err := portNumber(s.port)
		if err != nil {
			return config.Connection{}, err
		}
		c.Driver, c.Host, c.Port = d.driver, strings.TrimSpace(s.host), port
		c.Database = strings.TrimSpace(s.database)
		c.Username, c.Password = strings.TrimSpace(s.username), s.password
		if d.driver != "oracle" {
			c.SSLMode = s.tls
		}
	}
	if err := c.Validate(); err != nil {
		return config.Connection{}, errors.New("Check connection details")
	}
	return c, nil
}

func (m *Model) addProfile(c config.Connection) error {
	if c.SecretRef == "" && c.Env == "" && c.Driver != "sqlite" {
		return m.cfg.AddKeyring(c.Name, c.Production, c.DSN())
	}
	next := *m.cfg
	next.Connections = slices.Clone(next.Connections)
	next.AddConnection(c)
	if err := config.Save(&next); err != nil {
		return errors.New("Could not save connections. Check config permissions.")
	}
	*m.cfg = next
	return nil
}

func (m Model) updateForm(msg tea.Msg) (Model, tea.Cmd) {
	if key, ok := msg.(tea.KeyPressMsg); ok && key.String() == "esc" {
		m.SetActive(true)
		return m, nil
	}
	m.data.back = msg == huh.PrevField()
	_, cmd := m.form.Update(msg)
	switch m.form.State {
	case huh.StateAborted:
		m.SetActive(true)
		return m, nil
	case huh.StateCompleted:
		if m.data.driver == opProfile {
			m.view, m.op, m.form, m.err = viewOnePassword, &opPicker{}, nil, ""
			return m, nil
		}
		return m.saveForm(m.data.connection())
	}
	return m, cmd
}

func (m Model) saveForm(conn config.Connection, err error) (Model, tea.Cmd) {
	if err == nil {
		err = validateName(m.cfg, conn.Name)
	}
	if err == nil {
		err = m.addProfile(conn)
	}
	if err != nil {
		if m.op != nil {
			m.op.problem = err.Error()
			return m, nil
		}
		m.err = err.Error()
		m.buildForm()
		return m, m.form.Init()
	}
	// The saved profile contains only the new reference for server entries.
	saved := *m.cfg.ActiveConnection()
	m.SetActive(false)
	if !m.canConnect(saved) {
		m.active = true
		m.view = viewList
		m.list = m.buildList()
		m.list.Select(m.cfg.ActiveConnIndex)
		return m, nil
	}
	return m, func() tea.Msg { return ConnectionSavedMsg{Conn: saved} }
}
