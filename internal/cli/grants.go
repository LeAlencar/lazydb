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
	allowSQL         bool
	ttl              time.Duration
	maxBytes         int64
	budget           mcpserver.GrantBudget
}

func grantToolNames() []string {
	return append(mcpserver.GrantTools(), mcpserver.SQLExportTool)
}

func (g *grantOptions) flags(f *pflag.FlagSet) {
	f.StringVar(&g.id, "grant", "", "Select an active local task grant ID for mcp or capabilities")
	f.StringVar(&g.task, "task", "", "Public task ID for grants create or agent session (1–64 letters, digits, _, . or -)")
	f.StringVar(&g.report, "report", "", "Exact reviewed template for grants create. Grants only run_report and requires --output-dir, --output-format and --mask")
	f.StringArrayVar(&g.tools, "tool", nil, "Read-only tool for agent session or grants create (repeatable): "+strings.Join(mcpserver.GrantTools(), ", ")+". Only grants create accepts propose_export")
	f.BoolVar(&g.allowSQL, "allow-sql", false, "Allow arbitrary read-only SQL only with grants create --tool propose_export. Requires operator approval for each export")
	f.DurationVar(&g.ttl, "ttl", 0, "Lifetime for grants create, agent session or analysis save (1s to 1h)")
	f.Int64Var(&g.maxBytes, "max-bytes", mcpserver.MaxGrantBytes, "Maximum bytes per call for agent session or grants create, including both files and structured result")
	f.Int64Var(&g.budget.Calls, "total-calls", 0, "Maximum admitted tool calls across all sessions of a new grant, including failures")
	f.Int64Var(&g.budget.Rows, "total-rows", 0, "Maximum returned rows or paged catalog items across all sessions of a new grant")
	f.Int64Var(&g.budget.Bytes, "total-bytes", 0, "Maximum structured JSON and file bytes across all sessions of a new grant")
	f.Int64Var(&g.budget.Exports, "total-exports", 0, "Maximum successful exports across all sessions of a new export grant")
}

func grantFlags(f *pflag.FlagSet) bool {
	return f.Changed("grant") || f.Changed("task") || f.Changed("ttl") || f.Changed("tool") || f.Changed("report") || f.Changed("allow-sql") || f.Changed("max-bytes") ||
		f.Changed("total-calls") || f.Changed("total-rows") || f.Changed("total-bytes") || f.Changed("total-exports")
}

var errGrantsUsage = errors.New("use grants create --conn NAME --task ID --ttl DURATION with read-only --tool NAME, --report NAME or --tool propose_export --allow-sql. Exports require --output-dir DIR --output-format FORMAT --mask LABEL. Manage with grants list or grants revoke ID")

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
		if f.Arg(0) != "mcp" || f.NArg() != 1 || o.grant.id == "" || !only("grant", "timeout", "require-approval", "keep-receipts") || o.timeout <= 0 {
			return errors.New("use mcp --grant ID with optional --require-approval DIR, --keep-receipts N and positive --timeout. Task settings require grants create")
		}
		return nil
	}
	if f.Changed("format") && o.format != "json" && (o.format != "table" || o.json) {
		return errGrantsUsage
	}
	switch f.Arg(1) {
	case "create":
		common := []string{"json", "format", "conn", "task", "ttl", "limit", "timeout", "max-bytes", "total-calls", "total-rows", "total-bytes"}
		if f.NArg() != 2 || o.name == "" || o.grant.task == "" || !f.Changed("ttl") {
			return errGrantsUsage
		}
		if o.timeout <= 0 || o.timeout%time.Millisecond != 0 {
			return errors.New("grants create requires a positive whole-millisecond --timeout")
		}
		b := o.grant.budget
		if f.Changed("total-calls") && b.Calls <= 0 || f.Changed("total-rows") && b.Rows <= 0 ||
			f.Changed("total-bytes") && b.Bytes <= 0 || f.Changed("total-exports") && b.Exports <= 0 {
			return errors.New("grants create requires positive task totals")
		}
		if f.Changed("report") || f.Changed("allow-sql") || slices.Contains(o.grant.tools, mcpserver.SQLExportTool) {
			exportFlags := append(common, "output-dir", "output-format", "mask", "total-exports")
			if o.outputDir == "" || len(o.outputFormats) == 0 || len(o.maskArgs) == 0 {
				return errGrantsUsage
			}
			if f.Changed("report") {
				if o.grant.report == "" || !only(append(exportFlags, "report")...) {
					return errGrantsUsage
				}
			} else if !o.grant.allowSQL || !slices.Equal(o.grant.tools, []string{mcpserver.SQLExportTool}) || !only(append(exportFlags, "tool", "allow-sql")...) {
				return errGrantsUsage
			}
			if o.limit < 1 || o.limit > mcpserver.MaxGrantReportRows || o.grant.maxBytes < 1 || o.grant.maxBytes > mcpserver.MaxGrantReportBytes {
				return errors.New("export grants require --limit 1–1000000 and --max-bytes 1–268435456")
			}
			break
		}
		if f.Changed("total-exports") {
			return errors.New("--total-exports requires an export grant")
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

func (o options) grantScope() mcpserver.GrantScope {
	scope := mcpserver.GrantScope{
		Profile: o.name, Task: o.grant.task, Tools: o.grant.tools, AllowSQL: o.grant.allowSQL,
		TimeoutMS: o.timeout.Milliseconds(), MaxRows: o.limit, MaxBytes: o.grant.maxBytes,
	}
	if o.grant.budget != (mcpserver.GrantBudget{}) {
		scope.Budget = &o.grant.budget
	}
	return scope
}

func (p printer) grants(f *pflag.FlagSet, o options) int {
	var g mcpserver.Grant
	var grants []mcpserver.Grant
	var err error
	action := f.Arg(1)
	switch action {
	case "create":
		scope := o.grantScope()
		if o.grant.allowSQL {
			g, err = mcpserver.CreateSQLExportGrant(scope, o.grant.ttl, o.outputDir, o.outputFormats, o.maskArgs)
		} else if o.grant.report != "" {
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
			tools += " " + g.Report
		}
		if g.AllowSQL {
			tools += " (arbitrary read-only SQL, approval required)"
		}
		if len(g.Formats) > 0 {
			tools += " (" + strings.Join(g.Formats, ",") + ")"
		}
		fmt.Fprintf(p.out, "%s  %s  task %s  profile %s  %s  expires %s\n", g.ID, g.Status,
			g.Task, render.Cell(g.Profile), tools, g.ExpiresAt.Format(time.RFC3339Nano))
		if r := g.Remaining; r != nil {
			fmt.Fprintf(p.out, "  remaining %dms", r.TimeMS)
			for _, n := range []struct {
				label string
				left  *int64
				total int64
			}{{"calls", r.Calls, g.Budget.Calls}, {"rows", r.Rows, g.Budget.Rows}, {"bytes", r.Bytes, g.Budget.Bytes}, {"exports", r.Exports, g.Budget.Exports}} {
				if n.left != nil {
					fmt.Fprintf(p.out, "  %s %d/%d", n.label, *n.left, n.total)
				}
			}
			fmt.Fprintln(p.out)
		}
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
		add("conn", "task", "tool", "report", "allow-sql", "output-dir", "output-format", "mask", "ttl", "limit", "max-bytes", "timeout")
		totals := []string{"total-calls", "total-rows", "total-bytes", "total-exports"}
		add(totals...)
		flags := form.Flags
		for _, name := range totals {
			flags[name].Minimum, flags[name].Default = new(1), ""
		}
		flags["total-exports"].Requires = []string{"output-dir", "output-format", "mask"}
		for _, name := range []string{"conn", "task", "ttl"} {
			flags[name].Required = true
		}
		flags["conn"].Description = "Exact saved non-production profile name. Client aliases are never expanded."
		form.ExactlyOne = []string{"tool", "report"}
		flags["tool"].Enum = grantToolNames()
		flags["report"].Requires = []string{"output-dir", "output-format", "mask"}
		flags["allow-sql"].Requires = []string{"tool", "output-dir", "output-format", "mask"}
		flags["output-format"].Enum = mcpserver.ReportFormats()
		flags["output-format"].Description = "Approved report format, repeat once per format"
		flags["output-dir"].Description = "Existing private directory with a clean absolute path"
		flags["mask"].Description = "Required output labels, comma-separated. For saved reports these add to the profile masks."
		flags["limit"].Description = "Maximum rows or catalog items per call"
		flags["limit"].Minimum, flags["limit"].Maximum = new(1), new(mcpserver.MaxGrantReportRows)
		flags["max-bytes"].Minimum, flags["max-bytes"].Maximum = new(1), new(mcpserver.MaxGrantReportBytes)
		form.Constraints = []string{
			"Use a public task ID starting with an ASCII letter, digit or underscore, a lifetime of 1s to 1h and a whole-millisecond timeout.",
			"For read-only tools use distinct --tool values, --limit up to 200 and --max-bytes up to 1048576. query exposes the database role's read access.",
			"Optional positive --total-* limits are shared across sessions until the original --ttl expires. Calls count after schema validation, rows and bytes on success. Only export grants accept --total-exports.",
			"With --report only run_report is available. With --tool propose_export use --allow-sql and no other tool. Each proposal needs mcp --grant ID --require-approval DIR.",
			"Only these two export scopes accept and require --output-dir, --output-format and --mask. The row limit applies per file. All files and the receipt share one byte limit per call.",
		}
		form.Example = "lazydb grants create --conn reader --task review-42 --ttl 10m --tool tables --tool describe --total-calls 5 --json"
	case "revoke":
		form.Example = "lazydb grants revoke GRANT_ID --json"
	}
	form.Result = object(properties{"action": constant(action), "grant": schemas.of(mcpserver.Grant{})})
}
