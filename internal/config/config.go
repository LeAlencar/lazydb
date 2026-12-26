package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
)

// Connection holds the details for a single PostgreSQL connection.
type Connection struct {
	Name     string `json:"name"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Database string `json:"database"`
	Username string `json:"username"`
	Password string `json:"password"`
	SSLMode  string `json:"ssl_mode"`
}

// DSN builds a PostgreSQL connection string from the Connection fields.
func (c Connection) DSN() string {
	u := url.URL{
		Scheme: "postgres",
		User:   url.UserPassword(c.Username, c.Password),
		Host:   net.JoinHostPort(c.Host, strconv.Itoa(c.Port)),
		Path:   "/" + c.Database,
	}
	if c.SSLMode != "" {
		u.RawQuery = url.Values{"sslmode": {c.SSLMode}}.Encode()
	}
	return u.String()
}

// Validate checks that the Connection has all required fields populated.
func (c Connection) Validate() error {
	if c.Name == "" {
		return errors.New("connection name is required")
	}
	if c.Host == "" {
		return errors.New("host is required")
	}
	if c.Port < 1 || c.Port > 65535 {
		return fmt.Errorf("port must be between 1 and 65535, got %d", c.Port)
	}
	if c.Database == "" {
		return errors.New("database is required")
	}
	if c.Username == "" {
		return errors.New("username is required")
	}
	switch c.SSLMode {
	case "disable", "require", "verify-ca", "verify-full", "":
		// valid
	default:
		return fmt.Errorf("unknown ssl_mode %q", c.SSLMode)
	}
	return nil
}

// Config is the top-level application configuration.
type Config struct {
	Connections     []Connection `json:"connections"`
	ActiveConnIndex int          `json:"active_conn_index"`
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
