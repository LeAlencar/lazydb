package tui

import (
	"errors"
	"reflect"
	"slices"
	"strings"

	"github.com/lealencar/lazydb/internal/config"
)

const (
	createClient = "Create client"
	renameClient = "Rename client"
	moveProfile  = "Assign or move profile"
	changeGuard  = "Change production guard"
	starClient   = "Toggle favorite client"
)

// A change names the exact public metadata reviewed by the user. Never use
// the cursor, a remembered index or a tab's old owner to choose what to edit.
type clientChange struct {
	action, profile, from, to string
	production                bool
}

func (c clientChange) proposed(cfg *config.Config) (*config.Config, error) {
	if cfg.ValidateClients() != nil {
		return nil, errors.New("Check client ownership")
	}
	next := *cfg
	next.Clients = slices.Clone(cfg.Clients)
	find := func(name string) int {
		return slices.IndexFunc(cfg.Clients, func(g config.Client) bool { return g.Name == name })
	}
	src, dst := find(c.from), find(c.to)
	if c.action == renameClient || c.action == createClient {
		if strings.TrimSpace(c.to) != c.to || config.ValidateConnectionName(c.to) != nil {
			return nil, errors.New("Use a valid client name")
		}
		if dst >= 0 {
			return nil, errors.New("Client already exists")
		}
	}

	if c.action == renameClient || c.action == starClient {
		if src < 0 {
			return nil, errors.New("Client no longer exists")
		}
		if c.action == starClient {
			next.Clients[src].Favorite = !next.Clients[src].Favorite
		} else {
			next.Clients[src].Name = c.to
		}
	} else {
		i, err := cfg.Find(c.profile)
		if err != nil || cfg.Connections[i].Validate() != nil {
			return nil, errors.New("Check profile reference")
		}
		if cfg.ClientForProfile(c.profile) != c.from || cfg.Connections[i].Production != c.production {
			return nil, errors.New("Profile changed. Go back")
		}
		switch c.action {
		case changeGuard:
			next.Connections = slices.Clone(cfg.Connections)
			next.Connections[i].Production = !c.production
		case createClient, moveProfile:
			if c.action == createClient {
				dst = len(next.Clients)
				next.Clients = append(next.Clients, config.Client{Name: c.to})
			} else if dst < 0 || dst == src {
				return nil, errors.New("Choose another client")
			}
			if src >= 0 {
				profiles := slices.Clone(cfg.Clients[src].Profiles)
				j := slices.Index(profiles, c.profile)
				next.Clients[src].Profiles = slices.Delete(profiles, j, j+1)
			}
			next.Clients[dst].Profiles = append(slices.Clone(next.Clients[dst].Profiles), c.profile)
		default:
			return nil, errors.New("Unknown client action")
		}
	}
	if next.ValidateClients() != nil {
		return nil, errors.New("Check source and destination profiles and references")
	}
	return &next, nil
}

// Re-read before replacing the file so a stale browser cannot undo an
// external profile edit or persist a temporary --conn selection. Publish
// the changed slices to the shared config only after the atomic save.
func (c clientChange) save(cfg *config.Config) error {
	saved, err := config.Load()
	if err != nil {
		return errors.New("Cannot read config.json")
	}
	if !reflect.DeepEqual(saved.Clients, cfg.Clients) || !reflect.DeepEqual(saved.Connections, cfg.Connections) {
		return errors.New("Config changed. Restart")
	}
	next, err := c.proposed(saved)
	if err != nil {
		return err
	}
	if config.Save(next) != nil {
		return errors.New("Save failed. Check access")
	}
	cfg.Clients, cfg.Connections = next.Clients, next.Connections
	return nil
}

// Existing tabs retain their original identity, including history and
// layouts. A saved guard can only make an open tab more restrictive.
func (m Model) pinned(w *workspace) bool {
	return w.profileName != "" && m.cfg.ClientForProfile(w.profileName) != w.clientName
}

func (m *Model) protectProfile(name string) {
	targets := make(map[string]bool)
	for _, w := range m.tabs {
		if w.profileName == name {
			w.production = true
			if id := w.resolvedID(); id != "" {
				targets[id] = true
			}
		}
	}
	for _, w := range m.tabs {
		if targets[w.resolvedID()] {
			w.production = true
		}
	}
}
