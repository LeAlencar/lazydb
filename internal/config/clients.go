package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// A Client holds only references. A query names a snippet and a report names
// a saved template. Labels are local to one client and one kind of resource.
type Client struct {
	Name     string           `json:"name"`
	Profiles []string         `json:"profiles"`
	Queries  []ClientResource `json:"queries,omitempty"`
	Reports  []ClientResource `json:"reports,omitempty"`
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
		return errors.New("invalid client definition, use name, profiles and optional queries and reports by name")
	}
	return nil
}

func validClientName(s string) bool {
	return strings.TrimSpace(s) == s && ValidateConnectionName(s) == nil
}

// ValidateClients checks the definition separately from availability. A
// renamed profile or a deleted file must not prevent opening other clients.
func (c *Config) ValidateClients() error {
	names, owners := map[string]bool{}, map[string]bool{}
	for i, client := range c.Clients {
		if !validClientName(client.Name) || names[client.Name] {
			return fmt.Errorf("clients[%d]: expected a unique client name", i)
		}
		names[client.Name] = true
		if len(client.Profiles) == 0 {
			return fmt.Errorf("clients[%d]: expected at least one profile name", i)
		}
		for j, name := range client.Profiles {
			if !validClientName(name) || owners[name] {
				return fmt.Errorf("clients[%d].profiles[%d]: expected a profile name with a single owner", i, j)
			}
			owners[name] = true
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
