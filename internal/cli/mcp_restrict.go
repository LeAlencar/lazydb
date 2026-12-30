package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/mcpserver"
	"github.com/spf13/pflag"
)

var mcpRestrictCommand = command{"mcp restrict", "CLIENT --discovery FILE --file RECIPE --output-dir DIR [--allow-production] (--dry-run | --apply --review-id ID)", "Narrow approved MCP discovery grants for one client offline"}
var errMCPRestrictUsage = errors.New("use mcp restrict " + mcpRestrictCommand.Args + " with optional --json or --format table|json")

func describeMCPRestrict(form *helpForm, add func(...string), schemas *schemaBuilder) {
	add("discovery", "file", "output-dir", "dry-run", "apply", "review-id", "allow-production")
	form.Flags["discovery"].Required = true
	form.Flags["file"].Required = true
	form.Flags["output-dir"].Required = true
	form.ExactlyOne = []string{"dry-run", "apply"}
	form.Flags["apply"].Requires = []string{"review-id"}
	form.Flags["review-id"].Requires = []string{"apply"}
	form.Constraints = []string{
		"Use a version 1 TOML recipe with mode and tools. Catalog mode needs explicit schema/table pairs. Report tools need reports. For run_report supply masks with report and columns for every name.",
		"Every approved profile must belong to CLIENT by exact name. No alias expansion. Production requires --allow-production at both steps. Preview uses the default MCP timeout.",
		"Apply the unchanged plan to create discovery.toml in an existing private directory. Never replaces a file. Launch with mcp --discovery using the new file and retain any approval flags.",
		mcpserver.ClientPolicyNotice,
	}
	form.Result = schemas.of(mcpserver.ClientPolicyReview{})
	form.Example = "lazydb mcp restrict North --discovery approved.toml -f recipe.toml --output-dir reviewed --dry-run --json"
}

func (o options) mcpRestrict(ctx context.Context, f *pflag.FlagSet, duplicate string, out, stderr io.Writer) int {
	machine := o.json || o.format == "json" || o.format == "" && !isTerminal(out)
	fail := func(code int, err error) int { return report(stderr, machine, code, err) }
	invalid := f.NArg() != 3 || duplicate != "" || o.apply == o.dryRun || f.Changed("apply") != o.apply ||
		f.Changed("dry-run") != o.dryRun || f.Changed("review-id") != o.apply || o.apply && len(o.reviewID) != 64 ||
		f.Changed("allow-production") != o.batch.allowProduction || f.Changed("json") != o.json ||
		f.Changed("format") && o.format != "json" && (o.format != "table" || o.json)
	f.Visit(func(flag *pflag.Flag) {
		switch flag.Name {
		case "discovery", "file", "output-dir", "apply", "review-id", "dry-run", "allow-production", "json", "format":
		default:
			invalid = true
		}
	})
	if invalid || !agentPath(o.file) || !agentPath(o.discoveryPath) || !agentPath(o.outputDir) {
		return fail(2, errMCPRestrictUsage)
	}
	for _, path := range []string{o.file, o.discoveryPath} {
		if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() {
			return fail(2, errors.New("use regular local recipe and discovery files without symlinks"))
		}
	}
	dir, err := agentAbsolute(o.outputDir)
	if err != nil {
		return fail(2, errors.New("use an existing private output directory"))
	}
	if info, err := os.Lstat(dir); err != nil || !info.IsDir() {
		return fail(2, errors.New("use an existing private output directory without symlinks"))
	}
	plan, err := mcpserver.RestrictClientPolicy(ctx, mcpserver.ClientRestriction{
		Client: f.Arg(2), RecipePath: o.file, DiscoveryPath: o.discoveryPath, OutputDir: dir,
		AllowProduction: o.batch.allowProduction, ReviewID: o.reviewID, Timeout: o.timeout,
	})
	if ctx.Err() != nil && err != nil {
		return fail(1, ctx.Err())
	}
	if err != nil {
		return fail(2, err)
	}
	if machine {
		err = json.NewEncoder(out).Encode(plan)
	} else {
		err = printClientPolicy(out, plan)
	}
	if err != nil {
		if plan.Applied {
			return fail(1, errors.New("policy saved but could not write the receipt"))
		}
		return fail(1, errors.New("cannot write the policy review"))
	}
	return 0
}

func printClientPolicy(out io.Writer, plan mcpserver.ClientPolicyReview) error {
	table := &db.QueryResult{Columns: []string{"Connection", "Profile", "Production", "Mode", "Raw query", "Tools", "Catalog", "Reports", "Masks per report", "Expires", "Limits", "Output"}}
	for _, row := range plan.Connections {
		cells := []string{row.Name, row.Profile, strconv.FormatBool(row.Production), row.Mode, strconv.FormatBool(row.RawQuery), strings.Join(row.Tools, ", ")}
		for _, v := range []any{row.Catalog, row.Reports, row.MaskCounts, row.ExpiresAt, row.Limits, row.Output} {
			data, err := json.Marshal(v)
			if err != nil {
				return err
			}
			value := string(data)
			if value == "null" || value == `""` {
				value = "-"
			}
			cells = append(cells, value)
		}
		table.Rows = append(table.Rows, cells)
	}
	if _, err := fmt.Fprintln(out, plan.Client, plan.Notice); err != nil {
		return err
	}
	if err := (printer{out: out, width: 100}).table(table); err != nil {
		return err
	}
	if plan.Applied {
		_, err := fmt.Fprintln(out, "Saved discovery.toml")
		return err
	}
	_, err := fmt.Fprintln(out, "To save discovery.toml, repeat with --apply --review-id", plan.ReviewID)
	return err
}
