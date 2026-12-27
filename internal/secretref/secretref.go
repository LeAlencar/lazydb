// Package secretref resolves public references to a single private server URL.
// Validation and provider selection are offline. Never cache the result.
package secretref

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	maxURLBytes = 64 << 10
	timeout     = 10 * time.Second
)

// Reference is public profile metadata. An absent reference selects the
// existing profile types. An explicitly empty or repeated one must not.
type Reference string

var errReference = errors.New("invalid secret reference, see lazydb help connections add --json")

func (r *Reference) UnmarshalJSON(data []byte) error {
	var ref string
	if *r != "" || json.Unmarshal(data, &ref) != nil || ref == "" {
		return errReference
	}
	*r = Reference(ref)
	return nil
}

// Each provider owns its reference grammar and lookup. Only fixed commands
// belong here, never a program name or a command line from the profile.
type provider struct {
	valid func(string) bool
	read  func(context.Context, string) (string, error)
}

var providers = map[string]provider{
	"op": {valid: validOP, read: readOP},
}

func (r Reference) provider() (provider, error) {
	scheme, _, ok := strings.Cut(string(r), "://")
	p, known := providers[scheme]
	if !ok || !known || len(r) > 4096 || !p.valid(string(r)) {
		return provider{}, errReference
	}
	return p, nil
}

func (r Reference) Validate() error {
	_, err := r.provider()
	return err
}

func (r Reference) Resolve(ctx context.Context) (string, error) {
	p, err := r.provider()
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return "", err
	}
	dsn, err := p.read(ctx, string(r))
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err != nil {
		return "", err
	}
	if !serverURL(dsn) {
		return "", errors.New("secret must contain a single server database URL, see lazydb drivers")
	}
	return dsn, nil
}

// Require a single explicit host. In particular, pgx treats uppercase
// prefixes as keyword DSNs and can inherit a different default host.
// Drivers still validate engine-specific credentials and options on open.
func serverURL(dsn string) bool {
	if len(dsn) > maxURLBytes || !utf8.ValidString(dsn) || strings.Contains(dsn, "#") || strings.Count(dsn, "://") != 1 ||
		strings.IndexFunc(dsn, unicode.IsSpace) >= 0 || strings.IndexFunc(dsn, unicode.IsControl) >= 0 {
		return false
	}
	u, err := url.Parse(dsn)
	if err != nil || !strings.HasPrefix(dsn, u.Scheme+"://") || u.Hostname() == "" ||
		strings.Contains(u.Host, ",") || strings.HasSuffix(u.Host, ":") {
		return false
	}
	if port := u.Port(); port != "" {
		if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
			return false
		}
	}
	query, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return false
	}
	switch u.Scheme {
	case "postgres", "postgresql":
		return !query.Has("host") && !query.Has("hostaddr") && !query.Has("service")
	case "mysql", "mariadb", "sqlserver", "oracle":
		return true
	}
	return false
}
