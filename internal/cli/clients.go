package cli

import (
	"strings"

	"github.com/lealencar/lazydb/internal/clients"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
)

func clientGuide() any {
	return map[string]any{
		"offline": "clients [NAME] --json lists exact references from config.json, without opening targets or running SQL",
		"result":  "clients[].name, profiles (name, production, optional aliases), queries (snippet name, optional label), reports (template name, optional label)",
		"status":  "Each reference has status ok, missing, ambiguous, invalid or unavailable. Check status before use.",
		"target":  "Use --conn NAME or a listed --conn CLIENT/ALIAS such as --conn acme/prod. Names are case-sensitive. Grouping grants no permissions.",
		"aliases": "Map short names to owned saved profiles in clients[].aliases in config.json. Discovery lists qualified selectors on profiles with status ok.",
	}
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
	for _, group := range groups {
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
	return 0
}
