package cli

import (
	"fmt"
	"strings"

	"github.com/lealencar/lazydb/internal/clients"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/errcode"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/spf13/pflag"
)

func clientGuide() any {
	return map[string]any{
		"offline": "clients [NAME] --json lists exact references from config.json, without opening targets or running SQL",
		"create":  "clients add NAME [--profile NAME]... --json creates an empty workspace or groups existing unassigned profiles in one save",
		"result":  "clients[].name, profiles (name, production, optional aliases), queries (snippet name, optional label), reports (template name, optional label)",
		"status":  "Each reference has status ok, missing, ambiguous, invalid or unavailable. Check status before use.",
		"target":  "Use --conn NAME or a listed --conn CLIENT/ALIAS such as --conn acme/prod. Names are case-sensitive. Grouping grants no permissions.",
		"aliases": "Map short names to owned saved profiles in clients[].aliases in config.json. Discovery lists qualified selectors on profiles with status ok.",
	}
}

// The two-word form "clients add" still looks up a client named "add".
func addingClient(f *pflag.FlagSet) bool {
	return f.Arg(0) == "clients" && f.Arg(1) == "add" && f.NArg() == 3
}

const clientProfileHint = "Add saved connection names to the client's profiles array in config.json."

func (p printer) addClient(name string, profiles []string) int {
	cfg, err := config.Load()
	if err != nil {
		return report(p.err, p.machine, 1, errcode.Classify(err, errcode.InvalidProfile).New("cannot read config.json, see lazydb config check"))
	}
	if err := cfg.AddClient(name, profiles); err != nil {
		return report(p.err, p.machine, 2, err)
	}
	if err := config.Save(cfg); err != nil {
		return report(p.err, p.machine, 1, errcode.Redact(err, "cannot save config.json"))
	}
	if p.machine {
		return output(p.out, p.err, map[string]any{"action": "add", "name": name, "profiles": profiles})
	}
	fmt.Fprintln(p.out, "Created client", render.Cell(name))
	if len(profiles) == 0 {
		fmt.Fprintln(p.out, "No profiles.", clientProfileHint)
	}
	return 0
}

func (p printer) clients(name string) int {
	cfg, err := config.Load()
	if err != nil {
		return report(p.err, p.machine, 1, profileError(err))
	}
	groups, err := clients.List(cfg, name)
	if err != nil {
		return report(p.err, p.machine, 2, err)
	}
	p.audit.Result(len(groups), false)
	if p.machine {
		return output(p.out, p.err, map[string][]clients.Workspace{"clients": groups})
	}
	rows := &db.QueryResult{Columns: []string{"Client", "Kind", "Name", "Label / Alias", "Status"}}
	var empty bool
	for _, group := range groups {
		if len(group.Profiles) == 0 {
			rows.Rows = append(rows.Rows, []string{group.Name, "Workspace", "", "", "No profiles"})
			empty = true
		}
		for _, profile := range group.Profiles {
			kind := "Profile"
			if profile.Production {
				kind = "PROD profile"
			}
			rows.Rows = append(rows.Rows, []string{group.Name, kind, profile.Name, strings.Join(profile.Aliases, ", "), profile.Status})
		}
		for _, query := range group.Queries {
			rows.Rows = append(rows.Rows, []string{group.Name, "Query", query.Name, query.Label, query.Status})
		}
		for _, rpt := range group.Reports {
			rows.Rows = append(rows.Rows, []string{group.Name, "Report", rpt.Name, rpt.Label, rpt.Status})
		}
	}
	if err := p.table(rows); err != nil {
		return report(p.err, false, 1, err)
	}
	if empty {
		fmt.Fprintln(p.out, clientProfileHint)
	}
	return 0
}
