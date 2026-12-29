package mcpserver

import (
	"bytes"
	"errors"
	"io"
	"os"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
	"github.com/lealencar/lazydb/internal/catalog"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/export"
	"github.com/lealencar/lazydb/internal/reporttemplate"
)

// Policy is an immutable grant for one saved profile. Only a nil policy selects the
// legacy tool set. Empty allowlists never mean "all".
type Policy struct {
	profile   string
	mode      string
	grant     *grantBinding
	expiresAt *time.Time
	limits    executionLimits
	tools     map[string]bool
	reports   map[string]bool
	catalog   map[catalog.Name]bool
	cache     *contextCache
	output    *reportOutput
	masks     map[string]export.Mask

	source      policySource
	targetHash  string
	exportMask  export.Mask // Only for a reviewed SQL export, never a template.
	annotations catalog.Annotations
}

func (p *Policy) Profile() string { return p.profile }

type policyFile struct {
	Profile   string          `toml:"profile"`
	ExpiresAt *string         `toml:"expires_at"`
	Limits    executionLimits `toml:"limits"`
	Mode      string          `toml:"mode"`
	Tools     []string        `toml:"tools"`
	Reports   []string        `toml:"reports"`
	Catalog   []catalog.Name  `toml:"catalog"`
	Output    *reportOutput   `toml:"output"`

	ContextTTLSeconds *int                 `toml:"context_ttl_seconds"`
	Annotations       []catalog.Annotation `toml:"annotations"`
}

var errPolicy = errors.New("cannot read or validate MCP policy")

// LoadPolicy never includes a path, TOML excerpt or grant in an error.
func LoadPolicy(path string) (*Policy, error) {
	var file policyFile
	if err := decodePolicy(path, &file); err != nil {
		return nil, err
	}
	p, err := file.compileAt(path, "")
	if err != nil {
		return nil, err
	}
	if err := p.CheckExpiry(); err != nil {
		return nil, err
	}
	if p.writesFiles() {
		p.source = policySource{Path: path, Digest: fingerprint(file)}
	}
	return p, nil
}

func decodePolicy(path string, file any) error {
	f, err := os.Open(path)
	if err != nil {
		return errPolicy
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return errPolicy
	}
	return decodePolicyBytes(data, file)
}

func decodePolicyBytes(data []byte, file any) error {
	if len(data) > maxBytes {
		return errPolicy
	}
	meta, err := toml.NewDecoder(bytes.NewReader(data)).Decode(file)
	if err != nil || len(meta.Undecoded()) != 0 {
		return errPolicy
	}
	// The decoder also matches struct fields case-insensitively. Reject
	// aliases so two spellings cannot grant conflicting permissions.
	for _, key := range meta.Keys() {
		for _, part := range key {
			if strings.Trim(part, "abcdefghijklmnopqrstuvwxyz_") != "" {
				return errPolicy
			}
		}
	}
	return nil
}

// Validate each grant independently. TOML metadata paths cannot distinguish
// array elements, so use nil slices and pointers to detect omitted fields.
func (file policyFile) compile() (*Policy, error) {
	p, err := file.compileScope()
	if err != nil {
		return nil, err
	}
	if err := p.configureReports(file.Output); err != nil {
		return nil, err
	}
	return p, nil
}

// A client recipe and a saved grant share the same scope checks. Only an
// approved profile policy can supply a report output destination.
func (file policyFile) compileScope() (*Policy, error) {
	if config.ValidateConnectionName(file.Profile) != nil || file.Tools == nil {
		return nil, errPolicy
	}
	p := &Policy{profile: file.Profile, mode: file.Mode, tools: make(map[string]bool), reports: make(map[string]bool)}
	if err := p.configureLimits(file); err != nil {
		return nil, err
	}
	switch file.Mode {
	case "catalog":
		p.catalog = make(map[catalog.Name]bool)
		for _, n := range file.Catalog {
			if strings.TrimSpace(n.Schema) == "" || strings.TrimSpace(n.Table) == "" ||
				strings.ContainsRune(n.Schema, 0) || strings.ContainsRune(n.Table, 0) || p.catalog[n] {
				return nil, errPolicy
			}
			p.catalog[n] = true
		}
	case "reports-only", "database-role":
		if file.Catalog != nil {
			return nil, errPolicy
		}
	default:
		return nil, errPolicy
	}
	for _, name := range file.Tools {
		if p.tools[name] {
			return nil, errPolicy
		}
		switch name {
		case "ping", "schemas", "tables", "describe", "context", "join":
			if file.Mode == "reports-only" {
				return nil, errPolicy
			}
		case "list_reports", "describe_report", "run_report":
			// Each report tool also needs an explicit set of names.
		case "query":
			// SQL can read system catalogs and cross schemas. Never
			// advertise a catalog filter alongside arbitrary SQL.
			if file.Mode != "database-role" {
				return nil, errPolicy
			}
		default:
			return nil, errPolicy
		}
		p.tools[name] = true
	}
	if file.Annotations != nil {
		annotations, err := catalog.IndexAnnotations(file.Annotations)
		if err != nil || !p.tools["context"] {
			return nil, errPolicy
		}
		p.annotations = annotations
	}
	for _, name := range file.Reports {
		if !reporttemplate.ValidName(name) || p.reports[name] {
			return nil, errPolicy
		}
		p.reports[name] = true
	}
	if p.tools["list_reports"] || p.tools["describe_report"] || p.tools["run_report"] {
		if len(p.reports) == 0 || len(p.reports) > 32 {
			return nil, errPolicy
		}
	}
	return p, nil
}
