// Package secretref resolves public references to a single private server URL.
// Validation and provider selection are offline. Never cache the result.
package secretref

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"os/exec"
	"slices"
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
var errURL = errors.New("secret must contain a single server database URL, see lazydb drivers")

// Unavailable reports a failed provider read or unusable returned value.
// It says nothing about whether the referenced item exists.
func Unavailable(err error) bool {
	return errors.Is(err, errRead) || errors.Is(err, errField) || errors.Is(err, errURL)
}

func (r *Reference) UnmarshalJSON(data []byte) error {
	var ref string
	if *r != "" || json.Unmarshal(data, &ref) != nil || ref == "" {
		return errReference
	}
	*r = Reference(ref)
	return nil
}

// A provider parses one public reference into arguments for a fixed CLI.
// Keep all secret reads on the same bounded, cancellable execution path.
type provider struct {
	program string
	format  string
	args    func(string) ([]string, error)
	env     []string
}

var providers = map[string]provider{
	"bw": {program: "bw", format: "bw://item-uuid/password", args: bitwardenArgs},
	"op": {
		program: "op", format: "op://vault/item/field", args: opArgs,
		// Use an existing authorized session without desktop prompts or caching.
		env: []string{"OP_BIOMETRIC_UNLOCK_ENABLED=false", "OP_CACHE=false", "OP_DEBUG=false"},
	},
	"vault": {program: "vault", format: "vault://mount/key-path#field", args: vaultArgs},
}

// Formats lists the supported reference syntax without inspecting PATH or credentials.
func Formats() []string {
	formats := make([]string, 0, len(providers))
	for _, p := range providers {
		formats = append(formats, p.format)
	}
	slices.Sort(formats)
	return formats
}

// ProviderStatus describes only the public syntax and local executable.
// Never run the CLI or expose the resolved path or session environment.
type ProviderStatus struct {
	Executable string `json:"executable"`
	Format     string `json:"format"`
	Available  bool   `json:"available"`
}

func CheckProviders() []ProviderStatus {
	status := make([]ProviderStatus, 0, len(providers))
	for _, p := range providers {
		_, err := exec.LookPath(p.program)
		status = append(status, ProviderStatus{p.program, p.format, err == nil})
	}
	slices.SortFunc(status, func(a, b ProviderStatus) int { return strings.Compare(a.Format, b.Format) })
	return status
}

func (r Reference) command() (provider, []string, error) {
	scheme, _, ok := strings.Cut(string(r), "://")
	p, known := providers[scheme]
	if !ok || !known || len(r) > 4096 {
		return provider{}, nil, errReference
	}
	args, err := p.args(string(r))
	if err != nil {
		return provider{}, nil, errReference
	}
	return p, args, nil
}

// Executable returns the registered CLI name without looking it up or
// exposing the arguments built from the reference.
func (r Reference) Executable() string {
	p, _, _ := r.command()
	return p.program
}

func (r Reference) Validate() error {
	_, _, err := r.command()
	return err
}

func (r Reference) Resolve(ctx context.Context) (string, error) {
	p, args, err := r.command()
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return "", err
	}
	dsn, err := run(ctx, p.program, args, p.env...)
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err != nil {
		return "", err
	}
	if !serverURL(dsn) {
		return "", errURL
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
	case "postgres", "postgresql", "cockroachdb":
		return !query.Has("host") && !query.Has("hostaddr") && !query.Has("service")
	case "mysql", "mariadb", "clickhouse", "sqlserver", "oracle":
		return true
	}
	return false
}
