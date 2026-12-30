package mcpserver

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"time"

	"github.com/BurntSushi/toml"
	"github.com/lealencar/lazydb/internal/catalog"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/privatefile"
)

// Keep recipes separate from policyFile. A recipe cannot choose targets,
// export directories, lifetimes or resource budgets.
type clientRecipe struct {
	Version int            `toml:"version"`
	Mode    string         `toml:"mode"`
	Tools   []string       `toml:"tools"`
	Catalog []catalog.Name `toml:"catalog"`
	Reports []string       `toml:"reports"`
	Masks   []reportMask   `toml:"masks"`
}

func (r clientRecipe) compile() (*Policy, error) {
	if r.Version != 1 || len(r.Tools) == 0 || r.Mode == "catalog" && len(r.Catalog) == 0 {
		return nil, errPolicy
	}
	scope := policyFile{Profile: "recipe", Mode: r.Mode, Tools: r.Tools, Catalog: r.Catalog, Reports: r.Reports}
	p, err := scope.compileScope()
	if err != nil {
		return nil, err
	}
	if !p.tools["list_reports"] && !p.tools["describe_report"] && !p.tools["run_report"] && len(r.Reports) != 0 {
		return nil, errPolicy
	}
	if p.tools["run_report"] {
		if p.configureMasks(r.Masks) != nil {
			return nil, errPolicy
		}
	} else if r.Masks != nil {
		return nil, errPolicy
	}
	return p, nil
}

// intersectClientGrant takes an already validated and profile-bound grant.
// Build a fresh entry so narrowing a tool cannot leave behind its output,
// report names, annotations or cross-session context cache.
func intersectClientGrant(base, recipe *Policy) (policyFile, error) {
	out := policyFile{Profile: base.profile, Mode: "reports-only", Limits: base.limits}
	if base.expiresAt != nil {
		out.ExpiresAt = new(base.expiresAt.UTC().Format(time.RFC3339Nano))
	}
	var general, reports, run bool
	for _, tool := range slices.Sorted(maps.Keys(base.tools)) {
		if !recipe.tools[tool] {
			continue
		}
		out.Tools = append(out.Tools, tool)
		switch tool {
		case "list_reports", "describe_report", "run_report":
			reports = true
			run = run || tool == "run_report"
		default:
			general = true
		}
	}
	if len(out.Tools) == 0 {
		return policyFile{}, errPolicy
	}
	if general {
		out.Mode = "database-role"
		if base.catalog != nil || recipe.catalog != nil {
			out.Mode = "catalog"
			scope := base.catalog
			if scope == nil {
				scope = recipe.catalog
			}
			for n := range scope {
				if recipe.catalog == nil || recipe.catalog[n] {
					out.Catalog = append(out.Catalog, n)
				}
			}
			if len(out.Catalog) == 0 {
				return policyFile{}, errPolicy
			}
			slices.SortFunc(out.Catalog, func(a, b catalog.Name) int {
				return cmp.Or(cmp.Compare(a.Schema, b.Schema), cmp.Compare(a.Table, b.Table))
			})
		}
	}
	if reports {
		for _, name := range slices.Sorted(maps.Keys(base.reports)) {
			if recipe.reports[name] {
				out.Reports = append(out.Reports, name)
			}
		}
		if len(out.Reports) == 0 {
			return policyFile{}, errPolicy
		}
	}
	if run {
		output := *base.output
		output.Masks = nil
		for _, name := range out.Reports {
			// WithProfile supplied the saved required masks as well. Freeze
			// their union so a later profile edit cannot undo this review.
			columns := append(base.masks[name].Labels(), recipe.masks[name].Labels()...)
			slices.Sort(columns)
			output.Masks = append(output.Masks, reportMask{Report: name, Columns: slices.Compact(columns)})
		}
		out.Output = &output
	}
	return out, nil
}

const ClientPolicyNotice = "Discovery includes list_connections. Catalog scope filters metadata only. Masks apply to named reports only. Raw query can read anything the database role permits, including other tables and columns."

type ClientRestriction struct {
	Client, RecipePath, DiscoveryPath, OutputDir string
	AllowProduction                              bool
	Timeout                                      time.Duration
	ReviewID                                     string // Empty for preview.
}

// Only the operator sees this projection. Exclude credentials, paths, SQL,
// provider selectors and the actual mask labels.
type ClientPolicyReview struct {
	Client      string              `json:"client"`
	Applied     bool                `json:"applied"`
	ReviewID    string              `json:"review_id"`
	Connections []clientPolicyScope `json:"connections"`
	Notice      string              `json:"notice"`
}

type clientPolicyScope struct {
	Name       string         `json:"name"`
	Profile    string         `json:"profile"`
	Production bool           `json:"production"`
	Tools      []string       `json:"tools"`
	RawQuery   bool           `json:"raw_query"`
	Catalog    []catalog.Name `json:"catalog,omitempty"`
	Reports    []string       `json:"reports,omitempty"`
	MaskCounts map[string]int `json:"mask_counts,omitempty"`
	capabilityScope
}

var (
	errClientScope  = errors.New("use a valid client and approved discovery entries for exact profiles owned by that client")
	errClientRecipe = errors.New("invalid client recipe, check version, mode, tools, catalog pairs, report names and masks. Column allowlists are unsupported")
	errClientGrant  = errors.New("invalid, expired or conflicting grant, check common tools, catalog pairs, reports and private output directories")
	errClientOutput = errors.New("choose a private output directory with a new discovery.toml or an identical private copy")
)

// RestrictClientPolicy is offline. No profile can be selected by alias,
// active connection, environment fallback or client membership alone.
func RestrictClientPolicy(ctx context.Context, o ClientRestriction) (ClientPolicyReview, error) {
	var empty ClientPolicyReview
	if err := ctx.Err(); err != nil {
		return empty, err
	}
	cfg, err := config.LoadForImport()
	if err != nil || !config.ValidPublicName(o.Client) || cfg.ValidateClients() != nil {
		return empty, errClientScope
	}
	i := slices.IndexFunc(cfg.Clients, func(c config.Client) bool { return c.Name == o.Client })
	if i < 0 {
		return empty, errClientScope
	}
	var recipe clientRecipe
	if decodePolicy(o.RecipePath, &recipe) != nil {
		return empty, errClientRecipe
	}
	rules, err := recipe.compile()
	if err != nil {
		return empty, errClientRecipe
	}
	var approved discoveryFile
	if decodePolicy(o.DiscoveryPath, &approved) != nil {
		return empty, errClientGrant
	}
	base, err := approved.compile(o.DiscoveryPath)
	if err != nil {
		return empty, errClientGrant
	}

	// Bind the snapshot to the client (including aliases), the grants and
	// the selected profile settings without resolving or hashing passwords.
	bindings := []any{cfg.Clients[i], recipe, approved, o.AllowProduction}
	production := make(map[string]bool)
	var result discoveryFile
	for _, entry := range approved.Connections {
		if !config.ValidPublicName(entry.Profile) || cfg.ClientForProfile(entry.Profile) != o.Client {
			return empty, errClientScope
		}
		index, err := cfg.Find(entry.Profile)
		if err != nil {
			return empty, errClientScope
		}
		c := cfg.Connections[index]
		if c.Production && !o.AllowProduction {
			return empty, errors.New("approved production profiles require --allow-production for both review and apply")
		}
		production[c.Name] = c.Production
		p, err := base.grants[entry.Name].WithProfile(c)
		if err != nil || p.CheckExpiry() != nil {
			return empty, errClientGrant
		}
		grant, err := intersectClientGrant(p, rules)
		if err != nil {
			return empty, errClientGrant
		}
		result.Connections = append(result.Connections, discoveryEntry{entry.Name, grant})
		c.Password = ""
		bindings = append(bindings, c)
	}
	// Check the same templates and distinct output roots as startup.
	err = base.withWorkspaces(ctx, nil, func(ws workspaces) error {
		for _, entry := range result.Connections {
			w := ws[entry.Name]
			if w == nil {
				return errClientGrant
			}
			for _, name := range entry.Reports {
				bindings = append(bindings, w.reports.templates[name].SourceHash())
			}
			if entry.Output != nil {
				id, err := grantDirectoryID(w.reports.root)
				if err != nil {
					return errClientGrant
				}
				bindings = append(bindings, id)
			}
		}
		return ctx.Err()
	})
	if err != nil {
		return empty, errClientGrant
	}
	return result.publishClientPolicy(ctx, o, bindings, production)
}

// Reparse the exact bytes to be published through the normal policy decoder.
// Check equality before using the server's compiled policies for the preview.
func (file discoveryFile) publishClientPolicy(ctx context.Context, o ClientRestriction, bindings []any, production map[string]bool) (ClientPolicyReview, error) {
	var empty ClientPolicyReview
	var buf bytes.Buffer
	var parsed discoveryFile
	if toml.NewEncoder(&buf).Encode(file) != nil || decodePolicyBytes(buf.Bytes(), &parsed) != nil || !reflect.DeepEqual(file, parsed) {
		return empty, errClientGrant
	}
	path := filepath.Join(o.OutputDir, "discovery.toml")
	d, err := parsed.compile(path)
	if err != nil {
		return empty, errClientGrant
	}
	plan := ClientPolicyReview{Client: o.Client, Notice: ClientPolicyNotice}
	for _, entry := range parsed.Connections {
		p := d.grants[entry.Name]
		if p.CheckExpiry() != nil {
			return empty, errClientGrant
		}
		row := clientPolicyScope{
			Name: entry.Name, Profile: p.profile, Production: production[p.profile], Tools: entry.Tools, RawQuery: p.tools["query"],
			Catalog: entry.Catalog, Reports: entry.Reports, capabilityScope: p.capabilityScope(o.Timeout, entry.Tools),
		}
		for name, mask := range p.masks {
			if row.MaskCounts == nil {
				row.MaskCounts = make(map[string]int)
			}
			row.MaskCounts[name] = mask.SelectorCount()
		}
		plan.Connections = append(plan.Connections, row)
	}
	dir, err := os.OpenRoot(o.OutputDir)
	if err != nil {
		return empty, errClientOutput
	}
	defer dir.Close()
	id, err := grantDirectoryID(dir)
	if err != nil {
		return empty, errClientOutput
	}
	plan.ReviewID = fingerprint(append(bindings, path, id, buf.Bytes()))
	if plan.ReviewID == "" || o.ReviewID != "" && plan.ReviewID != o.ReviewID {
		return empty, errors.New("client, grants, recipe or destination changed, repeat --dry-run")
	}
	if err := ctx.Err(); err != nil {
		return empty, err
	}
	previous, err := privatefile.Read(path, maxBytes)
	if errors.Is(err, os.ErrNotExist) {
		if o.ReviewID != "" && privatefile.Publish(ctx, path, buf.Bytes()) != nil {
			return empty, errClientOutput
		}
	} else if err != nil || !bytes.Equal(previous, buf.Bytes()) {
		return empty, errClientOutput
	}
	plan.Applied = o.ReviewID != ""
	return plan, nil
}
