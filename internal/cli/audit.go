package cli

import (
	"io"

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
	case "config":
		if sub := f.Arg(1); sub == "path" || sub == "check" {
			action += " " + sub
		}
	case "connections":
		if sub := f.Arg(1); sub == "add" || sub == "migrate" || sub == "remove" {
			action += " " + sub
		}
	case "stats":
		if f.Arg(1) == "query" {
			action = "stats query"
		}
	case "report":
		if sub := f.Arg(1); executesTemplate(f) || reportDiscovery(f) {
			action += " " + sub
		}
	}
	op := audit.StartCLI(stderr, action)
	if action == "mcp" && f.Changed("discovery") {
		return op // Only individual tool calls have a target.
	}
	switch action {
	case "databases", "ping", "schemas", "tables", "describe", "search", "context", "join", "mcp", "report", "report run", "query", "report preview", "dashboard", "stats query", "explain", "watch":
		op.Target(o.name, o.demo)
	case "doctor":
		if !o.ping {
			break
		}
		op.Target(o.name, o.demo)
	}
	return op
}
