package tui

import (
	"context"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/text/unicode/norm"

	"github.com/lealencar/lazydb/internal/bookmark"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/reporttemplate"
	"github.com/lealencar/lazydb/internal/tui/components/sidebar"
)

const (
	globalLimit       = 100
	globalColumnLimit = 100
)

var globalKinds = []string{"", "profile", "client", "table", "view", "column", "query", "buffer", "report"}

// Keep display labels separate from raw, case-sensitive navigation targets.
// Neither the index nor a match holds credentials, SQL or result grids.
type globalHit struct {
	kind, name, source string
	client, value      string
	table              sidebar.TableSelectedMsg
	tab, buffer        int
	bookmark           *bookmark.Entry
}

func (w *workspace) searchLabel() string {
	label := w.profileName
	if w.clientName != "" {
		label = w.clientName + " / " + label
	} else if w.dsn == db.DemoDSN && label == "" {
		label = "demo"
	}
	if w.production {
		label = "PROD " + label
	}
	return strings.TrimSpace(label)
}

// Copy only public names on the event loop. In particular a buffer's
// regular label checks the SQL draft for changes, which search doesn't need.
func (m Model) globalNames() []globalHit {
	var hits []globalHit
	for i, w := range m.tabs {
		label := w.searchLabel()
		for _, b := range w.buffers {
			name := fmt.Sprintf("Draft %d", b.number)
			if b.path != "" {
				name = filepath.Base(b.path)
			}
			source := fmt.Sprintf("Tab %d #%d  %s", i+1, b.number, label)
			hits = append(hits, globalHit{kind: "buffer", name: name, source: source, tab: i, buffer: b.number})
		}
	}
	grouped := make(map[string]bool)
	owners := make(map[string]string)
	for _, c := range m.cfg.Clients {
		hits = append(hits, globalHit{kind: "client", name: c.Name, source: "Clients"})
		for _, name := range c.Profiles {
			owners[name] = c.Name
		}
		for _, ref := range c.Queries {
			grouped[ref.Name] = true
			if _, ok := m.cfg.Snippets[ref.Name]; ok {
				hits = append(hits, globalHit{kind: "query", name: ref.DisplayName(), source: c.Name + " / " + ref.Name, client: c.Name, value: ref.Name})
			}
		}
		for _, ref := range c.Reports {
			hits = append(hits, globalHit{kind: "report", name: ref.DisplayName(), source: c.Name + " / " + ref.Name, client: c.Name, value: ref.Name})
		}
	}
	for _, p := range m.cfg.Connections {
		source := owners[p.Name]
		if source == "" {
			source = "Connections"
		}
		if p.Production {
			source = "PROD " + source
		}
		hits = append(hits, globalHit{kind: "profile", name: p.Name, source: source})
	}
	for _, name := range slices.Sorted(maps.Keys(m.cfg.Snippets)) {
		if !grouped[name] {
			hits = append(hits, globalHit{kind: "query", name: name, source: "Snippets", value: name})
		}
	}
	return hits
}

type globalNamesMsg struct {
	names   []globalHit
	warning string
}

// Read the local directory and scoped bookmark labels once per opening.
// Filtering a term never reopens a file or a private store.
func loadGlobalNames(ctx context.Context, names []globalHit, store bookmark.Store, profile string) globalNamesMsg {
	var problems []string
	if store != (bookmark.Store{}) && ctx.Err() == nil {
		rows, err := store.Names(ctx)
		if err != nil {
			problems = append(problems, "bookmarks")
		}
		for _, e := range rows {
			source := "Bookmark / " + profile
			if e.Folder != "" {
				source += " / " + e.Folder
			}
			names = append(names, globalHit{kind: "query", name: e.Name, source: source, bookmark: &e})
		}
	}
	if ctx.Err() == nil {
		reports, err := reporttemplate.List()
		if err != nil {
			problems = append(problems, "reports")
		}
		for _, name := range reports {
			names = append(names, globalHit{kind: "report", name: name, source: "reports/", value: name})
		}
	}
	msg := globalNamesMsg{names: names}
	if len(problems) > 0 {
		msg.warning = "Unavailable: " + strings.Join(problems, ", ")
	}
	return msg
}

func splitGlobalTerm(term string) (int, string) {
	if kind, text, ok := strings.Cut(term, ":"); ok {
		if i := slices.Index(globalKinds, strings.ToLower(kind)); i > 0 {
			return i, strings.TrimLeft(text, " ")
		}
	}
	return 0, term
}

func searchFold(s string) string { return strings.ToLower(norm.NFC.String(s)) }

type globalMatches struct {
	hits                               []globalHit
	truncated, partial, missingColumns bool
}

// Rank names ahead of source matches. A bounded bucket per rank keeps
// catalog order on ties without sorting thousands of matching names.
func findGlobal(ctx context.Context, names []globalHit, schemas []sidebar.SchemaEntry, catalog *db.CatalogCache, term string, loadColumns bool) globalMatches {
	index, term := splitGlobalTerm(term)
	kind := globalKinds[index]
	term = searchFold(strings.TrimSpace(term))
	words := strings.Fields(term)
	var result globalMatches
	var ranks [4][]globalHit
	add := func(hit globalHit) {
		if kind != "" && kind != hit.kind {
			return
		}
		rank := 0
		if term != "" {
			name := searchFold(hit.name)
			switch {
			case name == term:
			case strings.HasPrefix(name, term):
				rank = 1
			case strings.Contains(name, term):
				rank = 2
			default:
				rank = 3
				text := searchFold(hit.source) + "." + name
				for _, word := range words {
					if !strings.Contains(text, word) {
						return
					}
				}
			}
		}
		if len(ranks[rank]) == globalLimit {
			result.truncated = true
			return
		}
		ranks[rank] = append(ranks[rank], hit)
	}
	for _, hit := range names {
		if ctx.Err() != nil {
			result.partial = true
			break
		}
		add(hit)
	}
	if kind == "" || kind == "table" || kind == "view" || kind == "column" {
		result.catalog(ctx, schemas, catalog, kind, loadColumns, add)
	}
	for _, group := range ranks {
		n := min(globalLimit-len(result.hits), len(group))
		result.hits = append(result.hits, group[:n]...)
		result.truncated = result.truncated || n < len(group)
	}
	return result
}

func (r *globalMatches) catalog(ctx context.Context, schemas []sidebar.SchemaEntry, catalog *db.CatalogCache, kind string, load bool, add func(globalHit)) {
	n := 0
	for _, schema := range schemas {
		for _, t := range schema.Tables {
			if ctx.Err() != nil {
				r.partial = true
				return
			}
			target := sidebar.TableSelectedMsg{Schema: schema.Name, Table: t.Name}
			k := "table"
			if t.IsView {
				k = "view"
			}
			add(globalHit{kind: k, name: t.Name, source: schema.Name, table: target})
			if kind != "" && kind != "column" || catalog == nil {
				continue
			}
			n++
			cols, ok := catalog.CachedColumnNames(schema.Name, t.Name)
			if !ok && load && n <= globalColumnLimit {
				rows, err := catalog.DescribeTable(ctx, schema.Name, t.Name)
				ok = err == nil
				for _, c := range rows {
					cols = append(cols, c.Name)
				}
			}
			if !ok {
				r.missingColumns = true
				continue
			}
			source := schema.Name + "." + t.Name
			for _, name := range cols {
				if ctx.Err() != nil {
					r.partial = true
					return
				}
				add(globalHit{kind: "column", name: name, source: source, table: target})
			}
		}
	}
}
