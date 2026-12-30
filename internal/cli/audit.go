package cli

import (
	"io"
	"strings"

	"github.com/lealencar/lazydb/internal/audit"
	"github.com/spf13/pflag"
)

const auditHelp = "Set " + audit.Environment + " to a private absolute directory to log CLI and MCP operation metadata. Off by default."

func (o options) startAudit(stderr io.Writer, f *pflag.FlagSet, parseFailed bool) *audit.Operation {
	if o.dryRun {
		return nil // Even a failed plan must leave the audit directory untouched.
	}
	cmd := f.Arg(0)
	if !parseFailed && (cmd == "" || cmd == "help" || o.help || o.version) {
		return nil // The database browser and help/version are outside the audit scope.
	}
	// Only recognize fixed subcommands. The second word of a report or
	// query can be an entire SQL statement.
	action := cmd
	switch cmd {
	case "mcp":
		if f.Arg(1) == "receipt" {
			action = "mcp receipt"
		}
	case "batch":
		if sub := f.Arg(1); sub == "report" || sub == "check" || sub == "deliver" {
			action += " " + sub
		}
	case "diff":
		if isQueryDiff(f) {
			action = "diff query"
		}
	case "analysis":
		if sub := f.Arg(1); sub == "save" || sub == "inspect" || sub == "read" || sub == "delete" || sub == "prune" {
			action += " " + sub
		}
	case "receipts":
		if sub := f.Arg(1); sub == "list" || sub == "trend" || sub == "paths" || sub == "clear" {
			action += " " + sub
		}
	case "schedule":
		if f.Arg(1) == "plan" {
			return nil
		}
		action += " " + f.Arg(1)
	case "grants":
		if sub := f.Arg(1); sub == "create" || sub == "list" || sub == "revoke" {
			action += " " + sub
		}
	case "clients":
		if addingClient(f) {
			action = "clients add"
		}
	case "config":
		if sub := f.Arg(1); sub == "path" || sub == "check" {
			action += " " + sub
		}
	case "connections":
		if sub := f.Arg(1); sub == "add" || sub == "import" || sub == "import-op" || sub == "op-list" || sub == "migrate" || sub == "remove" {
			action += " " + sub
		}
	case "stats":
		if f.Arg(1) == "query" {
			action = "stats query"
		}
	case "report":
		if sub := f.Arg(1); executesTemplate(f) || reportDiscovery(f) || sub == "bundle" || sub == "package" || sub == "verify" {
			action += " " + sub
		}
	}
	op := audit.StartCLI(stderr, action)
	// A slash may introduce a client alias. Wait for selection before
	// hashing these names, even if input validation fails before lookup.
	if strings.Contains(o.name, "/") {
		return op
	}
	if action == "mcp" && f.Changed("discovery") {
		return op // Only individual tool calls have a target.
	}
	switch action {
	case "databases", "ping", "schemas", "tables", "describe", "search", "context", "join", "mcp", "report", "report run", "report deliver", "report package", "report incremental", "query", "report preview", "report compare", "dashboard", "stats query", "explain", "watch":
		op.Target(o.name, o.demo)
	case "doctor":
		if !o.ping {
			break
		}
		op.Target(o.name, o.demo)
	}
	return op
}
