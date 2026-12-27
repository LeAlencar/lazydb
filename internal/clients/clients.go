// Package clients provides the same offline workspace directory to the
// browser and CLI. Discovery never resolves a profile or reads report SQL.
package clients

import (
	"errors"
	"slices"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/reporttemplate"
)

type Workspace struct {
	Name     string     `json:"name"`
	Profiles []Profile  `json:"profiles"`
	Queries  []Resource `json:"queries"`
	Reports  []Resource `json:"reports"`
}

type Profile struct {
	Name       string   `json:"name"`
	Aliases    []string `json:"aliases,omitempty"`
	Production bool     `json:"production"`
	Status     string   `json:"status"`
}

type Resource struct {
	config.ClientResource
	Status string `json:"status"`
}

// List returns all clients in configuration order or one exact match.
func List(cfg *config.Config, name string) ([]Workspace, error) {
	if err := cfg.ValidateClients(); err != nil {
		return nil, err
	}
	var reports []string
	var listErr error
	out := []Workspace{}
	for _, client := range cfg.Clients {
		if name != "" && client.Name != name {
			continue
		}
		w := Workspace{Name: client.Name, Profiles: []Profile{}, Queries: []Resource{}, Reports: []Resource{}}
		for _, profile := range client.Profiles {
			p := Profile{Name: profile, Status: "missing"}
			for _, c := range cfg.Connections {
				if c.Name != profile {
					continue
				}
				p.Production = p.Production || c.Production
				switch {
				case p.Status != "missing":
					p.Status = "ambiguous"
				case c.Validate() != nil:
					p.Status = "invalid"
				default:
					p.Status = "ok"
				}
			}
			// Only advertise ready-to-use selectors. Stale references keep
			// their canonical name and status for diagnosis.
			if p.Status == "ok" {
				for alias, target := range client.Aliases {
					if target == profile {
						p.Aliases = append(p.Aliases, client.Name+"/"+alias)
					}
				}
				slices.Sort(p.Aliases)
			}
			w.Profiles = append(w.Profiles, p)
		}
		for _, ref := range client.Queries {
			r := Resource{ref, "ok"}
			if _, ok := cfg.Snippets[ref.Name]; !ok {
				r.Status = "missing"
			}
			w.Queries = append(w.Queries, r)
		}
		if len(client.Reports) > 0 && reports == nil && listErr == nil {
			reports, listErr = reporttemplate.List()
		}
		for _, ref := range client.Reports {
			r := Resource{ref, "ok"}
			switch {
			case !reporttemplate.ValidName(ref.Name):
				return nil, errors.New("invalid saved report name in clients, see lazydb report list")
			case listErr != nil:
				r.Status = "unavailable"
			case !slices.Contains(reports, ref.Name):
				r.Status = "missing"
			}
			w.Reports = append(w.Reports, r)
		}
		out = append(out, w)
	}
	if name != "" && len(out) == 0 {
		return nil, errors.New("unknown client, see lazydb clients")
	}
	return out, nil
}

func Check(cfg *config.Config) error {
	all, err := List(cfg, "")
	if err != nil {
		return err
	}
	for _, w := range all {
		stale := func(r Resource) bool { return r.Status != "ok" }
		if slices.ContainsFunc(w.Profiles, func(p Profile) bool { return p.Status != "ok" }) ||
			slices.ContainsFunc(w.Queries, stale) || slices.ContainsFunc(w.Reports, stale) {
			return errors.New("unresolved client reference, check statuses in lazydb clients --json")
		}
	}
	return nil
}
