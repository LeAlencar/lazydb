package secretref

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// OPFields contains only public selectors. Each field is relative to Item,
// so a mapping cannot redirect a read to another vault, item or provider.
type OPFields struct {
	Item          string `json:"item"`
	Driver        string `json:"driver"`
	HostField     string `json:"host_field"`
	PortField     string `json:"port_field,omitempty"`
	DatabaseField string `json:"database_field,omitempty"`
	ServiceField  string `json:"service_field,omitempty"`
	UsernameField string `json:"username_field"`
	PasswordField string `json:"password_field"`
}

// WithDefaults fills conventional names for new profiles only. Persisted
// mappings must still be complete and explicit, apart from the optional port.
func (m OPFields) WithDefaults() OPFields {
	m.HostField = cmp.Or(m.HostField, "host")
	m.UsernameField = cmp.Or(m.UsernameField, "username")
	m.PasswordField = cmp.Or(m.PasswordField, "password")
	if m.Driver == "oracle" {
		m.ServiceField = cmp.Or(m.ServiceField, "service")
	} else {
		m.DatabaseField = cmp.Or(m.DatabaseField, "database")
	}
	return m
}

var (
	errMapping    = errors.New("invalid op_fields, check the driver, item and field names in lazydb help connections add --json")
	errField      = errors.New("expected valid, nonempty database fields in the 1Password item")
	dnsLabel      = regexp.MustCompile(`^[A-Za-z0-9_]([A-Za-z0-9_-]{0,61}[A-Za-z0-9_])?$`)
	oracleService = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.#$-]*$`)
)

// Reject unknown, repeated, null and explicitly empty selectors, including
// port_field. Only an omitted port_field may select the engine default.
func (m *OPFields) UnmarshalJSON(raw []byte) error {
	var v OPFields
	fields := map[string]*string{
		"item": &v.Item, "driver": &v.Driver, "host_field": &v.HostField, "port_field": &v.PortField,
		"database_field": &v.DatabaseField, "service_field": &v.ServiceField,
		"username_field": &v.UsernameField, "password_field": &v.PasswordField,
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	if first, err := d.Token(); err != nil || first != json.Delim('{') || *m != (OPFields{}) {
		return errMapping
	}
	for d.More() {
		key, err := d.Token()
		name, _ := key.(string)
		dst := fields[name]
		if err != nil || dst == nil || *dst != "" || d.Decode(dst) != nil || *dst == "" {
			return errMapping
		}
	}
	if _, err := d.Token(); err != nil || v == (OPFields{}) {
		return errMapping
	}
	*m = v
	return nil
}

func (m OPFields) Validate() error {
	switch m.Driver {
	case "postgres", "mysql", "mariadb", "clickhouse", "sqlserver", "cockroachdb":
		if m.DatabaseField == "" || m.ServiceField != "" {
			return errMapping
		}
	case "oracle":
		if m.ServiceField == "" || m.DatabaseField != "" {
			return errMapping
		}
	default:
		return errMapping
	}
	if !validOPPath(m.Item, 2) {
		return errMapping
	}
	names := []string{m.HostField, cmp.Or(m.DatabaseField, m.ServiceField), m.UsernameField, m.PasswordField}
	if m.PortField != "" {
		names = append(names, m.PortField)
	}
	seen := make(map[string]bool)
	for _, name := range names {
		key := strings.ToLower(name)
		if len(m.Item)+1+len(name) > 4096 || strings.Count(name, "/") > 1 || seen[key] {
			return errMapping
		}
		for part := range strings.SplitSeq(name, "/") {
			if !validOPName(part) {
				return errMapping
			}
		}
		seen[key] = true
	}
	return nil
}

// Resolve reads just the selected fields under one shared deadline. Never
// feed any returned value to a subsequent process, even as an argument.
func (m OPFields) Resolve(ctx context.Context, defaultPort int) (string, error) {
	if err := m.Validate(); err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	p := providers["op"]
	var host, database, username, password string
	port := strconv.Itoa(defaultPort)
	for _, field := range []struct {
		name string
		dst  *string
	}{
		{m.HostField, &host}, {m.PortField, &port},
		{cmp.Or(m.DatabaseField, m.ServiceField), &database},
		{m.UsernameField, &username}, {m.PasswordField, &password},
	} {
		if field.name == "" {
			continue
		}
		if err := ctx.Err(); err != nil {
			return "", err
		}
		value, err := runRaw(ctx, p.program, []string{"read", "--no-newline", m.Item + "/" + field.name}, p.env...)
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if err != nil {
			return "", err
		}
		if len(value) > maxURLBytes || !utf8.ValidString(value) || strings.TrimSpace(value) == "" ||
			strings.IndexFunc(value, unicode.IsControl) >= 0 {
			return "", errField
		}
		*field.dst = value
	}
	dsn, err := m.serverURL(host, port, database, username, password)
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	return dsn, err
}

func (m OPFields) serverURL(host, port, database, username, password string) (string, error) {
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		host = host[1 : len(host)-1]
		if !strings.Contains(host, ":") {
			return "", errField
		}
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		if ip.Zone() != "" {
			return "", errField
		}
	} else {
		if len(host) > 254 {
			return "", errField
		}
		for label := range strings.SplitSeq(strings.TrimSuffix(host, "."), ".") {
			if !dnsLabel.MatchString(label) {
				return "", errField
			}
		}
	}
	n, err := strconv.ParseUint(port, 10, 16)
	if err != nil || n == 0 {
		return "", errField
	}
	switch m.Driver {
	case "postgres", "cockroachdb":
		// pgx strips all leading slashes and may fall back to PGDATABASE.
		if strings.HasPrefix(database, "/") {
			return "", errField
		}
	case "mysql", "mariadb", "clickhouse":
		if strings.Contains(database, "/") {
			return "", errField
		}
	case "oracle":
		// The service is inserted into an Oracle Net connect descriptor.
		if !oracleService.MatchString(database) {
			return "", errField
		}
	}
	u := url.URL{
		Scheme: m.Driver, Host: net.JoinHostPort(host, strconv.FormatUint(n, 10)),
		User: url.UserPassword(username, password),
		Path: "/" + database, RawPath: "/" + url.PathEscape(database),
	}
	dsn := u.String()
	if !serverURL(dsn) {
		return "", errField
	}
	return dsn, nil
}
