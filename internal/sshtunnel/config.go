// Package sshtunnel provides agent-backed SSH forwarding for saved profiles.
package sshtunnel

import (
	"bytes"
	"encoding/json"
	"errors"
	"net"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

type Config struct {
	User       string `json:"user"`
	Host       string `json:"host"`
	Port       int    `json:"port,omitempty"`
	KnownHosts string `json:"known_hosts,omitempty"`
}

var (
	userName    = regexp.MustCompile(`^[a-zA-Z0-9_.-]+$`)
	hostName    = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.-]*$`)
	errEndpoint = errors.New("expected SSH user@host or user@host:port")
)

// Parse accepts a jump host, never a URL, password or SSH command line.
func Parse(endpoint, knownHosts string) (*Config, error) {
	user, host, ok := strings.Cut(endpoint, "@")
	if !ok {
		return nil, errEndpoint
	}
	c := &Config{User: user, Host: host, KnownHosts: knownHosts}
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		c.Host = host[1 : len(host)-1]
	} else if strings.Contains(host, ":") {
		h, port, err := net.SplitHostPort(host)
		if err != nil {
			return nil, errEndpoint
		}
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil || n == 0 {
			return nil, errEndpoint
		}
		c.Host, c.Port = h, int(n)
	}
	if err := c.Validate(); err != nil {
		return nil, err
	}
	return c, nil
}

func (c Config) Validate() error {
	if !userName.MatchString(c.User) || (!hostName.MatchString(c.Host) && net.ParseIP(c.Host) == nil) ||
		c.Port < 0 || c.Port > 65535 {
		return errEndpoint
	}
	if path := c.KnownHosts; path != "" && (!filepath.IsAbs(path) || strings.IndexFunc(path, unicode.IsControl) >= 0 || strings.Contains(path, "PRIVATE KEY")) {
		return errors.New("expected an absolute SSH known_hosts file path")
	}
	return nil
}

// Reject unsupported settings (including credentials) instead of silently
// ignoring a misspelled host key setting. Never echo a field or its value.
func (c *Config) UnmarshalJSON(data []byte) error {
	type plain Config
	value := plain{Port: 22}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(&value); err != nil || value.Port == 0 {
		return errors.New("invalid SSH settings, expected user, host, optional port and known_hosts")
	}
	*c = Config(value)
	return c.Validate()
}

func (c Config) Address() string {
	port := c.Port
	if port == 0 {
		port = 22
	}
	return net.JoinHostPort(c.Host, strconv.Itoa(port))
}
