package cli

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/errcode"
	"github.com/lealencar/lazydb/internal/mcpserver"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/spf13/pflag"
)

type grantOptions struct {
	id, task, report string
	tools            []string
	ttl              time.Duration
	maxBytes         int64
}

func (g *grantOptions) flags(f *pflag.FlagSet) {
	f.StringVar(&g.id, "grant", "", "MCP only: bind this session to an active local task grant ID")
	f.StringVar(&g.task, "task", "", "Public task ID for grants create (1–64 letters, digits, _, . or -)")
	f.StringVar(&g.report, "report", "", "Exact reviewed template for grants create. Grants only run_report and requires --output-dir, --output-format and --mask")
	f.StringArrayVar(&g.tools, "tool", nil, "Read-only tool for grants create (repeatable): "+strings.Join(mcpserver.GrantTools(), ", "))
	f.DurationVar(&g.ttl, "ttl", 0, "Lifetime for grants create (1s to 1h)")
	f.Int64Var(&g.maxBytes, "max-bytes", mcpserver.MaxGrantBytes, "Maximum bytes per call for grants create, including both files and structured result")
}

func grantFlags(f *pflag.FlagSet) bool {
	return f.Changed("grant") || f.Changed("task") || f.Changed("ttl") || f.Changed("tool") || f.Changed("report") || f.Changed("max-bytes")
}

var errGrantsUsage = errors.New("use grants create --conn NAME --task ID --ttl DURATION with either --tool NAME or --report NAME --output-dir DIR --output-format FORMAT --mask LABEL, grants list or grants revoke ID")

func (o options) validateGrant(f *pflag.FlagSet) error {
	only := func(names ...string) bool {
		ok := true
		f.Visit(func(flag *pflag.Flag) {
			if !slices.Contains(names, flag.Name) {
				ok = false
			}
		})
		return ok
	}
	if f.Arg(0) != "grants" {
		if f.Arg(0) != "mcp" || f.NArg() != 1 || o.grant.id == "" || !only("grant", "timeout", "require-approval") || o.timeout <= 0 {
			return errors.New("use mcp --grant ID with optional --require-approval DIR and positive --timeout. Task settings require grants create")
		}
		return nil
	}
	if f.Changed("format") && o.format != "json" && (o.format != "table" || o.json) {
		return errGrantsUsage
	}
	switch f.Arg(1) {
	case "create":
		common := []string{"json", "format", "conn", "task", "ttl", "limit", "timeout", "max-bytes"}
		if f.NArg() != 2 || o.name == "" || o.grant.task == "" || !f.Changed("ttl") {
			return errGrantsUsage
		}
		if o.timeout <= 0 || o.timeout%time.Millisecond != 0 {
			return errors.New("grants create requires a positive whole-millisecond --timeout")
		}
		if f.Changed("report") {
			if !only(append(common, "report", "output-dir", "output-format", "mask")...) ||
				o.grant.report == "" || o.outputDir == "" || len(o.outputFormats) == 0 || len(o.maskArgs) == 0 {
				return errGrantsUsage
			}
			if o.limit < 1 || o.limit > mcpserver.MaxGrantReportRows || o.grant.maxBytes < 1 || o.grant.maxBytes > mcpserver.MaxGrantReportBytes {
				return errors.New("report grants require --limit 1–1000000 and --max-bytes 1–268435456")
			}
			break
		}
		if len(o.grant.tools) == 0 || !only(append(common, "tool")...) {
			return errGrantsUsage
		}
		if o.limit < 1 || o.limit > db.MaxPageSize || o.grant.maxBytes < 1 || o.grant.maxBytes > mcpserver.MaxGrantBytes {
			return errors.New("tool grants require --limit 1–200 and --max-bytes 1–1048576")
		}
	case "list", "revoke":
		if !only("json", "format") || f.Arg(1) == "list" && f.NArg() != 2 ||
			f.Arg(1) == "revoke" && (f.NArg() != 3 || f.Arg(2) == "") {
			return errGrantsUsage
		}
	default:
		return errGrantsUsage
	}
	return nil
}

func (p printer) grants(f *pflag.FlagSet, o options) int {
	var g mcpserver.Grant
	var grants []mcpserver.Grant
	var err error
	action := f.Arg(1)
	switch action {
	case "create":
		scope := mcpserver.GrantScope{
			Profile: o.name, Task: o.grant.task, Tools: o.grant.tools,
			TimeoutMS: o.timeout.Milliseconds(), MaxRows: o.limit, MaxBytes: o.grant.maxBytes,
		}
		if o.grant.report != "" {
			g, err = mcpserver.CreateReportGrant(scope, o.grant.ttl, mcpserver.ReportGrantOptions{
				Name: o.grant.report, Directory: o.outputDir, Formats: o.outputFormats, Columns: o.maskArgs,
			})
		} else {
			g, err = mcpserver.CreateGrant(scope, o.grant.ttl)
		}
	case "list":
		grants, err = mcpserver.ListGrants()
	case "revoke":
		g, err = mcpserver.RevokeGrant(f.Arg(2))
	}
	if err != nil {
		code := 1
		if errcode.Classify(err, errcode.Failed) == errcode.InvalidInput {
			code = 2
		}
		return report(p.err, p.machine, code, err)
	}
	if action == "list" {
		p.audit.Result(len(grants), false)
		if p.machine {
			return output(p.out, p.err, map[string]any{"grants": grants})
		}
		if len(grants) == 0 {
			fmt.Fprintln(p.out, "No task grants.")
		}
	} else {
		p.audit.Target(g.Profile, false)
		if p.machine {
			return output(p.out, p.err, map[string]any{"action": action, "grant": g})
		}
		grants = []mcpserver.Grant{g}
	}
	for _, g := range grants {
		tools := strings.Join(g.Tools, ",")
		if g.Report != "" {
			tools += " " + g.Report + " (" + strings.Join(g.Formats, ",") + ")"
		}
		fmt.Fprintf(p.out, "%s  %s  task %s  profile %s  %s  expires %s\n", g.ID, g.Status,
			g.Task, render.Cell(g.Profile), tools, g.ExpiresAt.Format(time.RFC3339Nano))
	}
	return 0
}

func describeGrant(form *helpForm, add func(...string), schemas *schemaBuilder) {
	_, action, _ := strings.Cut(form.Name, " ")
	switch action {
	case "list":
		form.Result = object(properties{"grants": schemas.of([]mcpserver.Grant{})})
		return
	case "create":
		add("conn", "task", "tool", "report", "output-dir", "output-format", "mask", "ttl", "limit", "max-bytes", "timeout")
		flags := form.Flags
		for _, name := range []string{"conn", "task", "ttl"} {
			flags[name].Required = true
		}
		flags["conn"].Description = "Exact saved non-production profile name. Client aliases are never expanded."
		form.ExactlyOne = []string{"tool", "report"}
		flags["tool"].Enum = mcpserver.GrantTools()
		flags["report"].Requires = []string{"output-dir", "output-format", "mask"}
		for _, name := range flags["report"].Requires {
			flags[name].Requires = []string{"report"}
		}
		flags["output-format"].Enum = mcpserver.ReportFormats()
		flags["output-format"].Description = "Approved report format, repeat once per format"
		flags["output-dir"].Description = "Existing private directory with a clean absolute path"
		flags["mask"].Description = "Required output labels, comma-separated. Adds to the saved profile masks."
		flags["limit"].Description = "Maximum rows or catalog items per call"
		flags["limit"].Minimum, flags["limit"].Maximum = new(1), new(mcpserver.MaxGrantReportRows)
		flags["max-bytes"].Minimum, flags["max-bytes"].Maximum = new(1), new(mcpserver.MaxGrantReportBytes)
		form.Constraints = []string{
			"Use a public task ID starting with an ASCII letter, digit or underscore, a lifetime of 1s to 1h and a whole-millisecond timeout.",
			"With --tool use distinct tools, --limit up to 200 and --max-bytes up to 1048576. query exposes the database role's read access.",
			"With --report only run_report is available. The row limit applies per file. All files and the receipt share one byte limit per call.",
		}
		form.Example = "lazydb grants create --conn reader --task review-42 --ttl 10m --tool tables --tool describe --json"
	case "revoke":
		form.Example = "lazydb grants revoke GRANT_ID --json"
	}
	form.Result = object(properties{"action": constant(action), "grant": schemas.of(mcpserver.Grant{})})
}
