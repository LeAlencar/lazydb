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
