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
	id, task string
	tools    []string
	ttl      time.Duration
	maxBytes int64
}

func (g *grantOptions) flags(f *pflag.FlagSet) {
	f.StringVar(&g.id, "grant", "", "MCP only: bind this session to an active local task grant ID")
	f.StringVar(&g.task, "task", "", "Public task ID for grants create (1–64 letters, digits, _, . or -)")
	f.StringArrayVar(&g.tools, "tool", nil, "Read-only tool for grants create (repeatable): "+strings.Join(mcpserver.GrantTools(), ", "))
	f.DurationVar(&g.ttl, "ttl", 0, "Lifetime for grants create (1s to 1h)")
	f.Int64Var(&g.maxBytes, "max-bytes", mcpserver.MaxGrantBytes, "Maximum structured result bytes per call for grants create")
}

func grantFlags(f *pflag.FlagSet) bool {
	return f.Changed("grant") || f.Changed("task") || f.Changed("ttl") || f.Changed("tool") || f.Changed("max-bytes")
}

var errGrantsUsage = errors.New("use grants create --conn NAME --task ID --ttl DURATION --tool NAME [--tool NAME ...], grants list or grants revoke ID")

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
		if f.NArg() != 2 || !only("json", "format", "conn", "task", "tool", "ttl", "limit", "timeout", "max-bytes") ||
			o.name == "" || o.grant.task == "" || len(o.grant.tools) == 0 || !f.Changed("ttl") {
			return errGrantsUsage
		}
		if o.timeout <= 0 || o.timeout%time.Millisecond != 0 || o.limit < 1 || o.limit > db.MaxPageSize ||
			o.grant.maxBytes < 1 || o.grant.maxBytes > mcpserver.MaxGrantBytes {
			return errors.New("grants create requires --limit 1–200, --max-bytes 1–1048576 and a positive whole-millisecond --timeout")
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
		g, err = mcpserver.CreateGrant(mcpserver.GrantScope{
			Profile: o.name, Task: o.grant.task, Tools: o.grant.tools,
			TimeoutMS: o.timeout.Milliseconds(), MaxRows: o.limit, MaxBytes: o.grant.maxBytes,
		}, o.grant.ttl)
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
		fmt.Fprintf(p.out, "%s  %s  task %s  profile %s  %s  expires %s\n", g.ID, g.Status,
			g.Task, render.Cell(g.Profile), strings.Join(g.Tools, ","), g.ExpiresAt.Format(time.RFC3339Nano))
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
		add("conn", "task", "tool", "ttl", "limit", "max-bytes", "timeout")
		flags := form.Flags
		for _, name := range []string{"conn", "task", "tool", "ttl"} {
			flags[name].Required = true
		}
		flags["conn"].Description = "Exact saved non-production profile name. Client aliases are never expanded."
		flags["tool"].Enum = mcpserver.GrantTools()
		flags["limit"].Description = "Maximum rows or catalog items per call"
		flags["limit"].Minimum, flags["limit"].Maximum = new(1), new(db.MaxPageSize)
		flags["max-bytes"].Minimum, flags["max-bytes"].Maximum = new(1), new(mcpserver.MaxGrantBytes)
		form.Constraints = []string{"Use a public task ID starting with an ASCII letter, digit or underscore, distinct tools, 1s to 1h lifetime and a whole-millisecond timeout. query exposes the database role's read access."}
		form.Example = "lazydb grants create --conn reader --task review-42 --ttl 10m --tool tables --tool describe --json"
	case "revoke":
		form.Example = "lazydb grants revoke GRANT_ID --json"
	}
	form.Result = object(properties{"action": constant(action), "grant": schemas.of(mcpserver.Grant{})})
}
