package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"unicode/utf8"

	"github.com/lealencar/lazydb/internal/secretref"
	"github.com/lealencar/lazydb/internal/sshtunnel"
)

type Engine struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Port      int    `json:"port,omitempty"`
	Example   string `json:"example"`
	ReadQuery string `json:"read_query"`
}

var Engines = []Engine{
	{"postgres", "PostgreSQL", 5432, "postgres://user@host/db", "One statement in a read-only transaction"},
	{"sqlite", "SQLite", 0, "sqlite:///path/data.db", "SELECT, WITH, VALUES or EXPLAIN on a read-only file"},
	{"mysql", "MySQL", 3306, "mysql://user@host/db", "SELECT, WITH, SHOW, DESCRIBE, EXPLAIN, VALUES or TABLE in a read-only transaction"},
	{"mariadb", "MariaDB", 3306, "mariadb://user@host/db", "SELECT, WITH, SHOW, DESCRIBE, EXPLAIN, VALUES or TABLE in a read-only transaction"},
	{"sqlserver", "SQL Server", 1433, "sqlserver://user@host/db", "SELECT only, no leading WITH. Use a restricted login"},
	{"oracle", "Oracle", 1521, "oracle://user:password@host/service", "SELECT only, no WITH, FOR UPDATE, NEXTVAL or SYS"},
	{"clickhouse", "ClickHouse", 8443, "clickhouse://user@host/db", "SELECT only, HTTPS by default, readonly=1, no INTO, FORMAT, TOTALS, SETTINGS or token paging"},
	{"cockroachdb", "CockroachDB", 26257, "cockroachdb://user@host:26257/db?sslmode=verify-full", "SELECT, WITH or VALUES in a read-only transaction, including the editor"},
}

var envKey = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
var connectionStringName = regexp.MustCompile(`(?i)://|^(?:sqlite|duckdb):|(?:^|\s)(?:host|user|password|dbname|port|sslmode)\s*=`)

// Connection preserves legacy PostgreSQL profiles when Driver is empty.
type Connection struct {
	Production bool                `json:"production,omitempty"`
	Name       string              `json:"name"`
	Driver     string              `json:"driver,omitempty"`
	Env        string              `json:"env,omitempty"`
	SecretRef  secretref.Reference `json:"secret_ref,omitempty"`
	OPFields   secretref.OPFields  `json:"op_fields,omitzero"`
	Keyring    string              `json:"keyring,omitempty"`
	SSH        *sshtunnel.Config   `json:"ssh,omitempty"`
	Host       string              `json:"host,omitempty"`
	Port       int                 `json:"port,omitempty"`
	Database   string              `json:"database,omitempty"`
	Username   string              `json:"username,omitempty"`
	Password   string              `json:"password,omitempty"`
	SSLMode    string              `json:"ssl_mode,omitempty"`

	ReportMasks reportMasks `json:"required_report_masks,omitzero"`
}

// HasSecretRef identifies both kinds of provider-backed profiles, including
// invalid mappings that must never fall through to a different source.
func (c Connection) HasSecretRef() bool {
	return c.SecretRef != "" || c.OPFields != (secretref.OPFields{})
}

func (c Connection) Engine() Engine {
	if c.OPFields != (secretref.OPFields{}) {
		c.Driver = c.OPFields.Driver
	}
	for _, e := range Engines {
		if e.ID == c.Driver || (c.Driver == "" && e.ID == "postgres") {
			return e
		}
	}
	return Engine{}
}

func SQLiteDSN(path string) string {
	return "sqlite:" + (&url.URL{Path: filepath.ToSlash(path)}).EscapedPath()
}

// DSN never contacts a secret provider. Use ResolveDSNContext when connecting.
func (c Connection) DSN() string {
	if c.Keyring != "" || c.HasSecretRef() {
		return ""
	}
	if c.Env != "" {
		return os.Getenv(c.Env)
	}
	if c.Driver == "sqlite" {
		return SQLiteDSN(c.Database)
	}
	u := url.URL{
		Scheme: c.Engine().ID,
		User:   url.UserPassword(c.Username, c.Password),
		Host:   net.JoinHostPort(c.Host, strconv.Itoa(c.Port)),
		Path:   "/" + c.Database,
	}
	switch u.Scheme {
	case "postgres", "cockroachdb":
		if c.SSLMode != "" {
			u.RawQuery = url.Values{"sslmode": {c.SSLMode}}.Encode()
		}
	case "mysql", "mariadb", "clickhouse":
		u.RawQuery = "tls=" + strconv.FormatBool(c.SSLMode != "disable")
	case "sqlserver":
		u.RawQuery = "encrypt=" + strconv.FormatBool(c.SSLMode != "disable")
	}
	return u.String()
}

// ValidateConnectionName rejects connection strings in a public name field.
func ValidateConnectionName(name string) error {
	if !utf8.ValidString(name) || !validName(name) || connectionStringName.MatchString(name) {
		return errors.New("expected a connection name")
	}
	return nil
}

// Validate checks the profile offline, without resolving any credentials.
func (c Connection) Validate() error {
	if err := ValidateConnectionName(c.Name); err != nil {
		return err
	}
	if c.SSH != nil {
		if err := c.SSH.Validate(); err != nil {
			return err
		}
		if c.Driver == "sqlite" {
			return errors.New("SSH requires a network database")
		}
	}
	if c.OPFields != (secretref.OPFields{}) {
		if c != (Connection{
			Name: c.Name, Production: c.Production, OPFields: c.OPFields, SSH: c.SSH, ReportMasks: c.ReportMasks,
		}) {
			return errors.New("op_fields conflicts with other connection settings")
		}
		return c.OPFields.Validate()
	}
	if c.SecretRef != "" {
		if c != (Connection{
			Name: c.Name, Production: c.Production, SecretRef: c.SecretRef, SSH: c.SSH, ReportMasks: c.ReportMasks,
		}) {
			return errors.New("secret_ref conflicts with other connection settings")
		}
		return c.SecretRef.Validate()
	}
	if c.Keyring != "" {
		if !keyringRef.MatchString(c.Keyring) || c != (Connection{
			Name: c.Name, Production: c.Production, Keyring: c.Keyring, SSH: c.SSH, ReportMasks: c.ReportMasks,
		}) {
			return errors.New("invalid keyring profile")
		}
		return nil
	}
	if c.Env != "" {
		if !envKey.MatchString(c.Env) {
			return errors.New("expected an environment variable name")
		}
		return nil
	}
	if c.Engine().ID == "" {
		return errors.New("unknown database driver")
	}
	if c.Database == "" {
		return errors.New("database is required")
	}
	if c.Driver == "sqlite" {
		return nil
	}
	if c.Host == "" {
		return errors.New("host is required")
	}
	if c.Port < 1 || c.Port > 65535 {
		return fmt.Errorf("port must be between 1 and 65535, got %d", c.Port)
	}

	if c.Username == "" {
		return errors.New("username is required")
	}
	switch c.SSLMode {
	case "disable", "require", "verify-ca", "verify-full", "":
		// valid
	default:
		if c.SSH != nil {
			return errors.New("invalid ssl_mode for SSH database profile")
		}
		return fmt.Errorf("unknown ssl_mode %q", c.SSLMode)
	}
	return nil
}

// Session requires separate consent for free-form text and filter operands.
type Session struct {
	Enabled      bool `json:"enabled,omitempty"`
	Drafts       bool `json:"drafts,omitempty"`
	FilterValues bool `json:"filter_values,omitempty"`
}

// Config is the top-level application configuration.
type Config struct {
	Home               bool                  `json:"home,omitempty"`
	HomeReceipts       bool                  `json:"home_receipts,omitempty"`
	Clients            []Client              `json:"clients,omitempty"`
	Session            Session               `json:"session,omitzero"`
	RememberLayouts    bool                  `json:"remember_layouts,omitempty"`
	RememberPanes      bool                  `json:"remember_pane_layouts,omitempty"`
	RememberPalette    bool                  `json:"remember_palette,omitempty"`
	History            bool                  `json:"history,omitempty"`
	SkipCount          bool                  `json:"skip_count,omitempty"`
	Snippets           map[string]string     `json:"snippets,omitempty"`
	Keybindings        map[string]string     `json:"keybindings,omitempty"`
	VimNavigation      bool                  `json:"vim_navigation,omitempty"`
	AppearanceProfile  string                `json:"appearance_profile,omitempty"`
	AppearanceProfiles map[string]Appearance `json:"appearance_profiles,omitempty"`
	Appearance         Appearance            `json:"appearance,omitzero"`
	Connections        []Connection          `json:"connections"`
	ActiveConnIndex    int                   `json:"active_conn_index"`
}

// Find refuses ambiguous legacy profiles instead of picking an arbitrary target.
func (c *Config) Find(name string) (int, error) {
	if err := ValidateConnectionName(name); err != nil {
		return -1, err
	}
	index := -1
	for i, conn := range c.Connections {
		if conn.Name != name {
			continue
		}
		if index >= 0 {
			return -1, fmt.Errorf("ambiguous connection %q", name)
		}
		index = i
	}
	if index < 0 {
		return -1, fmt.Errorf("unknown connection %q, see lazydb connections", name)
	}
	return index, nil
}

// ActiveConnection returns the currently selected connection, or nil if none.
func (c *Config) ActiveConnection() *Connection {
	if len(c.Connections) == 0 || c.ActiveConnIndex < 0 || c.ActiveConnIndex >= len(c.Connections) {
		return nil
	}
	return &c.Connections[c.ActiveConnIndex]
}

// AddConnection appends a connection and sets it as active.
func (c *Config) AddConnection(conn Connection) {
	c.Connections = append(c.Connections, conn)
	c.ActiveConnIndex = len(c.Connections) - 1
}

// RemoveConnection removes the connection at the given index.
// If it was the active connection, the active index is reset to -1.
func (c *Config) RemoveConnection(index int) {
	if index < 0 || index >= len(c.Connections) {
		return
	}
	c.Connections = append(c.Connections[:index], c.Connections[index+1:]...)
	if c.ActiveConnIndex == index {
		c.ActiveConnIndex = -1
	} else if c.ActiveConnIndex > index {
		c.ActiveConnIndex--
	}
}
