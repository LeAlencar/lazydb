package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/lealencar/lazydb/internal/secretref"
)

const (
	MaxImportBytes    = 1 << 20
	MaxImportProfiles = 1000
)

// ImportProfile is the public projection. Never serialize the input or a
// Connection as a plan, even when validation succeeds.
type ImportProfile struct {
	Name       string `json:"name"`
	Source     string `json:"source"`
	Production bool   `json:"production"`
	Client     string `json:"client,omitempty"`
}

// Keep the input separate from Connection. Adding a field to the saved
// format must never implicitly allow it in a manifest.
type importServerSource struct {
	Env       *string             `json:"env,omitempty"`
	SecretRef *string             `json:"secret_ref,omitempty"`
	OPFields  *secretref.OPFields `json:"op_fields,omitempty"`
}

type importEntry struct {
	importServerSource
	Name       string  `json:"name"`
	SQLite     *string `json:"sqlite"`
	Production bool    `json:"production"`
	Client     *string `json:"client"`
}

// The standard decoder overwrites duplicate fields, folds case, treats null
// as absent and replaces invalid Unicode. Check tokens before typed decoding.
// Existing config can contain null slices and user-defined map keys.
func validImportValue(d *json.Decoder, manifest bool, depth int, parent string) bool {
	if depth > 16 {
		return false
	}
	token, err := d.Token()
	if err != nil || manifest && token == nil {
		return false
	}
	switch token {
	case json.Delim('{'):
		seen := make(map[string]bool)
		for d.More() {
			key, err := d.Token()
			name, ok := key.(string)
			if err != nil || !ok || strings.ContainsRune(name, utf8.RuneError) {
				return false
			}
			// Report names are user keys in version 2 import-op profiles.
			if manifest && !(depth == 3 && parent == "required_report_masks") && strings.Trim(name, "abcdefghijklmnopqrstuvwxyz_") != "" {
				return false
			}
			// Preserve user labels in maps. Struct fields, by contrast, are
			// matched case-insensitively by encoding/json. The typed decoder
			// still rejects unsupported fields in the saved configuration.
			labels := depth == 1 && (parent == "snippets" || parent == "appearance_profiles") ||
				depth == 3 && parent == "aliases"
			if !manifest && !labels {
				if utf8.RuneCountInString(name) != len(name) {
					return false
				}
				name = strings.ToLower(name)
			}
			if seen[name] || !validImportValue(d, manifest, depth+1, name) {
				return false
			}
			seen[name] = true
		}
	case json.Delim('['):
		for i := 0; d.More(); i++ {
			if manifest && i >= MaxImportProfiles || !validImportValue(d, manifest, depth+1, "") {
				return false
			}
		}
	default:
		s, _ := token.(string)
		return !strings.ContainsRune(s, utf8.RuneError)
	}
	_, err = d.Token()
	return err == nil
}

func decodeImportJSON(raw []byte, dst any, manifest bool) bool {
	if !utf8.Valid(raw) || !json.Valid(raw) || !validImportValue(json.NewDecoder(bytes.NewReader(raw)), manifest, 0, "") {
		return false
	}
	return decodeImportFields(raw, dst)
}

func decodeImportFields(raw []byte, dst any) bool {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	return d.Decode(dst) == nil
}

// LoadForImport refuses to rewrite unrecognized settings or replace a symlink.
// Unlike normal startup, a missing file is the only implicit empty config.
func LoadForImport() (*Config, error) {
	path, err := Path()
	if err != nil {
		return nil, errors.New("cannot locate config.json, check the user configuration directory")
	}
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return &Config{ActiveConnIndex: -1}, nil
	}
	if err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("use a regular config.json file without symlinks")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, errors.New("cannot read config.json, check file permissions")
	}
	var cfg *Config
	if !decodeImportJSON(raw, &cfg, false) || cfg == nil {
		return nil, errors.New("check config.json for invalid settings, duplicate fields or unknown fields")
	}
	return cfg, nil
}

var importName = regexp.MustCompile(`^[\p{L}\p{N}_][\p{L}\p{M}\p{N}_. -]{0,127}$`)

// ValidPublicName limits public identifiers in imports and report receipts.
func ValidPublicName(s string) bool {
	return importName.MatchString(s) && strings.TrimSpace(s) == s && !keyringRef.MatchString(s)
}

func (entry importEntry) connection() (Connection, ImportProfile, error) {
	c := Connection{Name: entry.Name, Production: entry.Production}
	public := ImportProfile{Name: entry.Name, Production: entry.Production}
	if !ValidPublicName(entry.Name) {
		return c, public, errors.New("use a public name of up to 128 letters, digits, spaces, dots, hyphens or underscores")
	}
	if entry.Client != nil {
		if !ValidPublicName(*entry.Client) {
			return c, public, errors.New("expected a public client name")
		}
		public.Client = *entry.Client
	}
	sources := 0
	for _, set := range []bool{entry.Env != nil, entry.SecretRef != nil, entry.OPFields != nil, entry.SQLite != nil} {
		if set {
			sources++
		}
	}
	if sources != 1 {
		return c, public, errors.New("provide exactly one of env, secret_ref, op_fields or sqlite")
	}
	if entry.SQLite == nil {
		// Decode only the allowlisted source using the saved profile schema.
		// Its strict decoder rejects unsupported fields and invalid references
		// without reading a provider or echoing the original value.
		source, err := json.Marshal(entry.importServerSource)
		if err != nil || !decodeImportFields(source, &c) || c.Validate() != nil || entry.Env != nil && c.Env == "" {
			return c, public, errors.New("expected a valid env, secret_ref or op_fields source, see lazydb help connections add --json")
		}
		public.Source = "env"
		if entry.SecretRef != nil {
			public.Source = "secret_ref"
		}
		if entry.OPFields != nil {
			public.Source = "op_fields"
		}
	} else {
		path := *entry.SQLite
		if strings.TrimSpace(path) == "" || strings.Contains(strings.TrimPrefix(path, filepath.VolumeName(path)), ":") ||
			strings.HasPrefix(filepath.ToSlash(path), "//") || strings.IndexFunc(path, unicode.IsControl) >= 0 {
			return c, public, errors.New("sqlite requires a local file path")
		}
		abs, err := filepath.Abs(path)
		if err != nil {
			return c, public, errors.New("cannot resolve sqlite path")
		}
		info, err := os.Stat(abs)
		if err != nil || !info.Mode().IsRegular() {
			return c, public, errors.New("sqlite must point to an existing regular file")
		}
		c.Driver, c.Database, public.Source = "sqlite", abs, "sqlite"
	}
	return c, public, nil
}

// PlanImport builds a separate candidate. Nothing in the live configuration
// changes, including client profile slices, if validation or saving fails.
func (cfg *Config) PlanImport(raw []byte) (*Config, []ImportProfile, error) {
	var manifest struct {
		Version  int               `json:"version"`
		Profiles []json.RawMessage `json:"profiles"`
	}
	if len(raw) > MaxImportBytes || !decodeImportJSON(raw, &manifest, true) {
		return nil, nil, fmt.Errorf("expected one UTF-8 JSON object with version and up to %d profiles, unique lowercase fields and no nulls", MaxImportProfiles)
	}
	if manifest.Version != 1 || len(manifest.Profiles) == 0 {
		return nil, nil, errors.New("expected version 1 and a nonempty profiles array")
	}

	batch, err := cfg.newImportBatch()
	if err != nil {
		return nil, nil, err
	}
	public := make([]ImportProfile, len(manifest.Profiles))
	for i, rawEntry := range manifest.Profiles {
		var entry importEntry
		if !decodeImportFields(rawEntry, &entry) {
			return nil, nil, fmt.Errorf("profiles[%d]: use name and one of env, secret_ref, op_fields or sqlite, optional string client and boolean production", i)
		}
		c, item, err := entry.connection()
		if err != nil {
			return nil, nil, fmt.Errorf("profiles[%d]: %w", i, err)
		}
		if err := batch.add(c, item.Client); err != nil {
			return nil, nil, fmt.Errorf("profiles[%d]: %w", i, err)
		}
		public[i] = item
	}
	return batch.next, public, nil
}

type importBatch struct {
	next    *Config
	names   map[string]bool
	clients map[string]int
}

func (cfg *Config) newImportBatch() (*importBatch, error) {
	if cfg.ValidatePreferences() != nil {
		return nil, errors.New("fix client ownership or invalid preferences in config.json, see lazydb config check")
	}
	if cfg.ActiveConnIndex < -1 || cfg.ActiveConnIndex >= max(1, len(cfg.Connections)) {
		return nil, errors.New("fix active_conn_index in config.json")
	}
	names := make(map[string]bool)
	for i, c := range cfg.Connections {
		if names[c.Name] || c.Engine().ID == "" || c.Validate() != nil {
			return nil, fmt.Errorf("fix invalid or duplicate saved connections[%d] before import", i)
		}
		names[c.Name] = true
	}
	next := *cfg
	if len(cfg.Connections) == 0 {
		next.ActiveConnIndex = -1 // An omitted index must never select the first import.
	}
	next.Connections = slices.Clone(cfg.Connections)
	next.Clients = slices.Clone(cfg.Clients)
	clients := make(map[string]int)
	for i, client := range cfg.Clients {
		clients[client.Name] = i
		next.Clients[i].Profiles = slices.Clone(client.Profiles)
		for _, name := range client.Profiles {
			if !names[name] {
				return nil, fmt.Errorf("fix missing profile references in clients[%d] before import", i)
			}
		}
	}

	return &importBatch{next: &next, names: names, clients: clients}, nil
}

func (b *importBatch) add(c Connection, client string) error {
	if b.names[c.Name] {
		return errors.New("choose a new name unique across saved and imported profiles")
	}
	if client != "" {
		j, ok := b.clients[client]
		if !ok {
			return errors.New("unknown client, see lazydb clients")
		}
		owner := &b.next.Clients[j]
		owner.Profiles = append(owner.Profiles, c.Name)
	}
	b.names[c.Name] = true
	b.next.Connections = append(b.next.Connections, c)
	return nil
}
