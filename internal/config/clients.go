package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// A Client holds only references. A query names a snippet and a report names
// a saved template. Labels are local to one client and one kind of resource.
type Client struct {
	Name        string            `json:"name"`
	Profiles    []string          `json:"profiles"`
	Favorite    bool              `json:"favorite,omitempty"`
	Aliases     ClientAliases     `json:"aliases,omitempty"`
	Queries     []ClientResource  `json:"queries,omitempty"`
	Reports     []ClientResource  `json:"reports,omitempty"`
	ReportTheme ClientReportTheme `json:"report_theme,omitempty"`
}

// ClientReportTheme names one local definition beside the saved reports.
// Reject repeated settings instead of silently replacing a client's identity.
type ClientReportTheme string

func (t *ClientReportTheme) UnmarshalJSON(data []byte) error {
	var file string
	if *t != "" || json.Unmarshal(data, &file) != nil || !ValidThemeFile(file) {
		return errors.New("expected one local report_theme filename")
	}
	*t = ClientReportTheme(file)
	return nil
}

func ValidThemeFile(file string) bool {
	stem, ok := strings.CutSuffix(file, ".json")
	return ok && ValidReportName(stem)
}

type ClientAliases map[string]string

// A second aliases field or repeated key must never redirect an earlier
// selection. Decoding directly into a map would silently keep the last value.
func (a *ClientAliases) UnmarshalJSON(data []byte) error {
	invalid := errors.New("expected a single aliases object with unique names")
	d := json.NewDecoder(bytes.NewReader(data))
	if first, err := d.Token(); err != nil || first != json.Delim('{') || *a != nil || !utf8.Valid(data) {
		return invalid
	}
	aliases := ClientAliases{}
	for d.More() {
		key, err := d.Token()
		name, ok := key.(string)
		var target string
		if err != nil || !ok || aliases[name] != "" || d.Decode(&target) != nil || target == "" {
			return invalid
		}
		aliases[name] = target
	}
	if _, err := d.Token(); err != nil {
		return invalid
	}
	*a = aliases
	return nil
}

type ClientResource struct {
	Name  string `json:"name"`
	Label string `json:"label,omitempty"`
}

func (r ClientResource) DisplayName() string {
	if r.Label != "" {
		return r.Label
	}
	return r.Name
}

// Reject inline credentials, statements and misspelled reference fields.
// Keep the decoder's input (including unknown keys) out of diagnostics.
func (c *Client) UnmarshalJSON(data []byte) error {
	type definition Client
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if dec.Decode((*definition)(c)) != nil {
		return errors.New("invalid client definition, use name, profiles and optional favorite, aliases, queries, reports and report_theme (NAME.json)")
	}
	return nil
}

func validClientName(s string) bool {
	return strings.TrimSpace(s) == s && ValidateConnectionName(s) == nil
}

// AddClient checks the whole ownership change before applying it. Only new
// references need to resolve, and validation never opens a connection.
func (c *Config) AddClient(name string, profiles []string) error {
	next := *c
	client := Client{Name: name, Profiles: append([]string{}, profiles...)}
	next.Clients = append(slices.Clip(c.Clients), client)
	if err := next.ValidateClients(); err != nil {
		return err
	}
	for i, profile := range profiles {
		index, err := c.Find(profile)
		if err != nil {
			return fmt.Errorf("profile %d must match exactly one saved name, see lazydb connections", i+1)
		}
		if c.Connections[index].Validate() != nil {
			return fmt.Errorf("profile %d is invalid, check config.json", i+1)
		}
	}
	c.Clients = next.Clients
	return nil
}

var shortAlias = regexp.MustCompile(`^[\pL\pN_][\pL\pN_.-]*$`)

// ValidateClients checks the definition separately from availability. A
// renamed profile or a deleted file must not prevent opening other clients.
func (c *Config) ValidateClients() error {
	names, owners := map[string]bool{}, map[string]bool{}
	for i, client := range c.Clients {
		if !validClientName(client.Name) {
			return fmt.Errorf("clients[%d]: expected a valid client name", i)
		}
		if names[client.Name] {
			return fmt.Errorf("clients[%d]: client already exists", i)
		}
		names[client.Name] = true
		for j, name := range client.Profiles {
			if !validClientName(name) {
				return fmt.Errorf("clients[%d].profiles[%d]: expected a valid profile name", i, j)
			}
			if owners[name] {
				return fmt.Errorf("clients[%d].profiles[%d]: profile already assigned, use each profile only once", i, j)
			}
			owners[name] = true
		}
		for alias, target := range client.Aliases {
			qualified := client.Name + "/" + alias
			if !shortAlias.MatchString(alias) || !validClientName(qualified) || !slices.Contains(client.Profiles, target) {
				return fmt.Errorf("clients[%d].aliases: expected a short name mapped to a profile owned by this client", i)
			}
			if slices.ContainsFunc(c.Connections, func(p Connection) bool { return p.Name == qualified }) {
				return fmt.Errorf("clients[%d].aliases: ambiguous alias conflicts with a saved connection name", i)
			}
		}
		for _, group := range []struct {
			kind string
			refs []ClientResource
		}{{"queries", client.Queries}, {"reports", client.Reports}} {
			refs, labels := map[string]bool{}, map[string]bool{}
			for j, ref := range group.refs {
				label := ref.DisplayName()
				if !validClientName(ref.Name) || !validClientName(label) || refs[ref.Name] || labels[label] {
					return fmt.Errorf("clients[%d].%s[%d]: expected a unique resource name and label", i, group.kind, j)
				}
				refs[ref.Name], labels[label] = true, true
			}
		}
	}
	return nil
}

// Only the final slash can introduce a short alias. Existing client and
// connection names may themselves contain slashes.
func (c *Config) clientAlias(name string) (string, bool) {
	i := strings.LastIndexByte(name, '/')
	if i < 0 {
		return "", false
	}
	for _, client := range c.Clients {
		if client.Name == name[:i] {
			if target, ok := client.Aliases[name[i+1:]]; ok {
				return target, true
			}
		}
	}
	return "", false
}

// IsClientAlias reserves qualified selectors against profile mutations.
func (c *Config) IsClientAlias(name string) bool {
	_, ok := c.clientAlias(name)
	return ok
}

// ResolveConnection is for explicit --conn selections only. Policy files,
// persisted references and profile management use exact saved names via Find.
func (c *Config) ResolveConnection(name string) (int, error) {
	target, alias := c.clientAlias(name)
	if !alias {
		return c.Find(name)
	}
	if err := c.ValidateClients(); err != nil {
		return -1, err
	}
	index, err := c.Find(target)
	if err != nil || c.Connections[index].Validate() != nil {
		return -1, errors.New("unresolved client alias, check profile status in lazydb clients --json")
	}
	return index, nil
}

// ClientForProfile uses the exact saved name, never a DSN or list position.
func (c *Config) ClientForProfile(name string) string {
	for _, client := range c.Clients {
		if slices.Contains(client.Profiles, name) {
			return client.Name
		}
	}
	return ""
}

// AddClientProfile stages a reference on a working copy of Config. Copy the
// changed slices so a failed profile save leaves the original intact.
func (c *Config) AddClientProfile(clientName, profileName string) error {
	if err := c.ValidateClients(); err != nil {
		return err
	}
	if !validClientName(profileName) {
		return errors.New("expected a profile name without leading or trailing whitespace")
	}
	i := slices.IndexFunc(c.Clients, func(client Client) bool { return client.Name == clientName })
	if i < 0 {
		return errors.New("unknown client, see lazydb clients")
	}
	if owner := c.ClientForProfile(profileName); owner != "" {
		if owner != clientName {
			return errors.New("profile name already belongs to another client")
		}
		// Recreating a missing profile restores its existing reference.
		return nil
	}
	c.Clients = slices.Clone(c.Clients)
	c.Clients[i].Profiles = append(slices.Clip(c.Clients[i].Profiles), profileName)
	return nil
}
