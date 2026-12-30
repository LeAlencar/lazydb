package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lealencar/lazydb/internal/audit"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/errcode"
	"github.com/lealencar/lazydb/internal/mcpserver"
	"github.com/spf13/pflag"
)

const (
	agentSessionArgs  = "--conn NAME --task ID --ttl DURATION [--tool NAME]... [--apply]"
	sessionTool       = "ping"
	sessionTimeout    = 5 * time.Second
	sessionRows       = 20
	sessionBytes      = 64 << 10
	sessionTotalCalls = 10
	sessionTotalRows  = 100
	sessionTotalBytes = 256 << 10
)

var errAgentSessionUsage = errors.New("use lazydb agent session " + agentSessionArgs + " with one exact public profile and distinct read-only tools. See lazydb help agent session --json")

var agentSessionFlags = []string{"conn", "task", "ttl", "tool", "timeout", "limit", "max-bytes", "total-calls", "total-rows", "total-bytes", "apply"}

// Both forms use grant for the reviewed scope. Only apply returns the
// store's receipt, including its actual ID, status and absolute expiry.
type agentSessionPreview struct {
	Applied bool                 `json:"applied"`
	TTL     string               `json:"ttl"`
	Grant   mcpserver.GrantScope `json:"grant"`
	Next    string               `json:"next"`
}

type agentSessionReceipt struct {
	Applied bool            `json:"applied"`
	TTL     string          `json:"ttl"`
	Grant   mcpserver.Grant `json:"grant"`
	Launch  []string        `json:"launch"`
	Check   []string        `json:"check"`
	Revoke  []string        `json:"revoke"`
	Next    string          `json:"next"`
}

func describeAgentSession(form *helpForm, add func(...string), schemas *schemaBuilder) {
	add(agentSessionFlags...)
	flags := form.Flags
	for _, name := range []string{"conn", "task", "ttl"} {
		flags[name].Required = true
	}
	flags["conn"].Description = "Exact public name of one saved non-production profile. No aliases or implicit target."
	flags["tool"].Description = "Repeat for distinct read-only tools. An explicit list replaces the default."
	flags["tool"].Enum, flags["tool"].Default = mcpserver.GrantTools(), sessionTool
	flags["apply"].Description = "Create a new grant and print the stdio launch, status and revocation commands."
	flags["timeout"].Description = "Maximum time per call in whole milliseconds, bounded by the grant expiry"
	flags["limit"].Description = "Maximum rows or paged catalog items per call"
	flags["max-bytes"].Description = "Maximum structured result bytes per call"
	flags["total-bytes"].Description = "Maximum structured result bytes across all calls using this grant"
	flags["timeout"].Default = sessionTimeout.String()
	flags["limit"].Default, flags["limit"].Maximum = strconv.Itoa(sessionRows), new(db.MaxPageSize)
	flags["max-bytes"].Default, flags["max-bytes"].Maximum = strconv.Itoa(sessionBytes), new(mcpserver.MaxGrantBytes)
	flags["total-calls"].Default = strconv.Itoa(sessionTotalCalls)
	flags["total-rows"].Default = strconv.Itoa(sessionTotalRows)
	flags["total-bytes"].Default = strconv.Itoa(sessionTotalBytes)
	for _, name := range []string{"limit", "max-bytes", "total-calls", "total-rows", "total-bytes"} {
		flags[name].Minimum = new(1)
	}
	form.Constraints = []string{
		"Offline preview by default. Use a public task ID starting with an ASCII letter, digit or underscore, a lifetime of 1s to 1h and a positive whole-millisecond timeout.",
		"query exposes the database role's read access. Use grants create for separate export scopes.",
		"Each --apply starts a fresh lifetime and budget. All processes using the same grant share the totals. Only apply returns command arrays including the executable.",
	}
	preview, applied := schemas.of(agentSessionPreview{}), schemas.of(agentSessionReceipt{})
	preview.Properties["applied"], applied.Properties["applied"] = constant(false), constant(true)
	// The general grant schema also covers exports and unbudgeted grants.
	for _, result := range []*schema{preview, applied} {
		grant := result.Properties["grant"]
		for _, name := range []string{"allow_sql", "report", "formats"} {
			delete(grant.Properties, name)
		}
		for _, name := range []string{"budget", "remaining"} {
			if counters := grant.Properties[name]; counters != nil {
				grant.Required = append(grant.Required, name)
				delete(counters.Properties, "exports")
				counters.Required = append(counters.Required, "calls", "rows", "bytes")
			}
		}
		tools := grant.Properties["tools"]
		tools.MinItems, tools.UniqueItems = new(1), true
		for _, tool := range flags["tool"].Enum {
			tools.Items.Enum = append(tools.Items.Enum, tool)
		}
	}
	form.Result = &schema{OneOf: []*schema{preview, applied}}
	form.Example = "lazydb agent session --conn reader --task review-42 --ttl 10m --tool tables --tool describe --json"
}

func (o options) sessionScope(f *pflag.FlagSet, duplicate string) (mcpserver.GrantScope, error) {
	invalid := duplicate != "" || f.NArg() != 2 || !config.ValidPublicName(o.name) || o.grant.task == "" || !f.Changed("ttl")
	f.Visit(func(flag *pflag.Flag) {
		if flag.Name != "json" && flag.Name != "format" && !slices.Contains(agentSessionFlags, flag.Name) {
			invalid = true
		}
	})
	if invalid || f.Changed("apply") != o.apply || f.Changed("json") != o.json ||
		f.Changed("format") && o.format != "json" && (o.format != "table" || o.json) {
		return mcpserver.GrantScope{}, errAgentSessionUsage
	}
	// Only omitted flags get defaults. Zero must never disable accounting.
	if !f.Changed("tool") {
		o.grant.tools = []string{sessionTool}
	}
	if !f.Changed("timeout") {
		o.timeout = sessionTimeout
	}
	if !f.Changed("limit") {
		o.limit = sessionRows
	}
	if !f.Changed("max-bytes") {
		o.grant.maxBytes = sessionBytes
	}
	b := &o.grant.budget
	if !f.Changed("total-calls") {
		b.Calls = sessionTotalCalls
	}
	if !f.Changed("total-rows") {
		b.Rows = sessionTotalRows
	}
	if !f.Changed("total-bytes") {
		b.Bytes = sessionTotalBytes
	}
	if o.timeout <= 0 || o.timeout%time.Millisecond != 0 || b.Calls <= 0 || b.Rows <= 0 || b.Bytes <= 0 {
		return mcpserver.GrantScope{}, errors.New("agent session requires a positive whole-millisecond timeout and positive task totals")
	}
	return o.grantScope(), nil
}

func (o options) agentSession(ctx context.Context, f *pflag.FlagSet, duplicate string, out, stderr io.Writer) (code int) {
	machine := o.json || o.format == "json" || o.format != "table" && !isTerminal(out)
	fail := func(code int, err error) int { return report(stderr, machine, code, err) }
	scope, err := o.sessionScope(f, duplicate)
	if err != nil {
		return fail(2, err)
	}
	if err := ctx.Err(); err != nil {
		return fail(1, err)
	}
	var op *audit.Operation
	var g mcpserver.Grant
	if o.apply {
		op = audit.StartCLI(stderr, "grants create")
		g, err = mcpserver.CreateGrant(scope, o.grant.ttl)
	} else {
		err = mcpserver.ValidateGrant(scope, o.grant.ttl)
	}
	// Reject invalid scopes and profiles before writing any state, even
	// an audit file. Record actual store operations like grants create.
	if err != nil {
		switch errcode.Classify(err, errcode.Failed) {
		case errcode.InvalidInput:
			return fail(2, errors.New("use a public task ID, distinct read-only tools, --ttl 1s to 1h, --limit 1–200 and --max-bytes 1–1048576"))
		case errcode.Failed:
			op.Finish(ctx.Err(), true)
		}
		return fail(1, err)
	}
	op.Target(g.Profile, false)
	defer func() { op.Finish(ctx.Err(), code != 0) }()
	ttl := o.grant.ttl.String()
	next := "Review these limits, then repeat with --apply to create a new grant."
	if o.apply {
		next = "Run the launcher under operator control. Give the agent only stdio and revoke the grant when done."
	}
	if slices.Contains(scope.Tools, "query") {
		next = "query can read everything visible to the database role. " + next
	}
	var receipt agentSessionReceipt
	if o.apply {
		receipt = agentSessionReceipt{
			Applied: true, TTL: ttl, Grant: g, Next: next,
			Launch: []string{"lazydb", "mcp", "--grant", g.ID},
			Check:  []string{"lazydb", "grants", "list", "--json"},
			Revoke: []string{"lazydb", "grants", "revoke", g.ID, "--json"},
		}
		if f.Changed("timeout") {
			receipt.Launch = append(receipt.Launch, "--timeout", o.timeout.String())
		}
		if machine {
			return output(out, stderr, receipt)
		}
	} else if machine {
		return output(out, stderr, agentSessionPreview{TTL: ttl, Grant: scope, Next: next})
	}
	var b strings.Builder
	if o.apply {
		fmt.Fprintf(&b, "Grant %s · %s · expires %s\n", g.ID, g.Status, g.ExpiresAt.Format(time.RFC3339Nano))
	} else {
		fmt.Fprintln(&b, "Preview · no grant created")
	}
	fmt.Fprintf(&b, "Non-production profile %s · task %s · lifetime %s\n", scope.Profile, scope.Task, ttl)
	fmt.Fprintf(&b, "Tools     %s\n", strings.Join(scope.Tools, ", "))
	fmt.Fprintf(&b, "Per call  %d ms · %d rows · %d bytes\n", scope.TimeoutMS, scope.MaxRows, scope.MaxBytes)
	fmt.Fprintf(&b, "Totals    %d calls · %d rows · %d bytes\n", scope.Budget.Calls, scope.Budget.Rows, scope.Budget.Bytes)
	fmt.Fprintln(&b, next)
	if o.apply {
		fmt.Fprintf(&b, "Launch    %s\nStatus    %s\nRevoke    %s\n", strings.Join(receipt.Launch, " "), strings.Join(receipt.Check, " "), strings.Join(receipt.Revoke, " "))
	}
	if _, err := io.WriteString(out, b.String()); err != nil {
		return fail(1, err)
	}
	return 0
}
