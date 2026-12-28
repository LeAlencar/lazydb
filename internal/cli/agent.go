package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/errcode"
	"github.com/lealencar/lazydb/internal/mcpserver"
	"github.com/spf13/pflag"
)

const agentInitArgs = "--client codex|claude --output-dir DIR (--demo | --conn NAME | --policy FILE | --discovery FILE) [--apply]"

var errAgentInitUsage = errors.New("use lazydb agent init " + agentInitArgs + " with optional --json or --format table|json")

type agentPlan struct {
	Client      string                `json:"client"`
	Directory   string                `json:"directory"`
	Applied     bool                  `json:"applied"`
	Files       []agentFile           `json:"files"`
	Mode        string                `json:"mode"`
	Tools       []string              `json:"tools"`
	Connections []mcpserver.ToolScope `json:"connections,omitempty"`
	MCPConfig   string                `json:"mcp_config"`
	Import      string                `json:"import,omitempty"`
	Next        string                `json:"next"`
	Remove      string                `json:"remove"`
}

type agentFile struct {
	Path   string `json:"path"`
	Action string `json:"action"`
}

func describeAgentInit(form *helpForm, add func(...string), schemas *schemaBuilder) {
	add("client", "output-dir", "demo", "conn", "policy", "discovery", "apply")
	form.Flags["client"].Required = true
	form.Flags["client"].Enum = []string{"codex", "claude"}
	form.Flags["client"].Description = "Project layout for Codex or Claude Code"
	form.Flags["output-dir"].Required = true
	form.Flags["output-dir"].Description = "Existing project directory"
	form.Flags["conn"].Description = "Exact saved public profile name without aliases"
	form.Flags["apply"].Description = "Create missing files after validation. Never replace existing settings."
	form.ExactlyOne = []string{"demo", "conn", "policy", "discovery"}
	form.Constraints = []string{
		"Preview by default. No client launch, database access, credential resolution or fallback to LAZYDB_DSN.",
		"Use a trusted project directory. Existing settings without a lazydb entry require manual import. Conflicting entries fail.",
		"Policy paths become absolute. Keep policies, profiles and credentials under operator control. Confirm the actual scope with tools/list.",
	}
	form.Result = schemas.of(agentPlan{})
	form.Result.Properties["client"].Enum = []any{"codex", "claude"}
	form.Result.Properties["files"].Items.Properties["action"].Enum = []any{"create", "unchanged", "manual_import"}
	form.Example = "lazydb agent init --client codex --output-dir . --demo --json"
}

func (o options) agentInit(ctx context.Context, f *pflag.FlagSet, duplicate string, out, stderr io.Writer) int {
	machine := o.json || o.format == "json" || o.format != "table" && !isTerminal(out)
	fail := func(code int, err error) int { return report(stderr, machine, code, err) }
	targets := 0
	invalid := duplicate != "" || f.NArg() != 2 || f.Arg(1) != "init"
	f.Visit(func(flag *pflag.Flag) {
		switch flag.Name {
		case "client", "output-dir", "apply", "json", "format":
		case "demo", "conn", "policy", "discovery":
			targets++
			if flag.Value.String() == "" {
				invalid = true
			}
		default:
			invalid = true
		}
	})
	if invalid || targets != 1 || f.Changed("demo") != o.demo || f.Changed("apply") != o.apply || f.Changed("json") != o.json ||
		f.Changed("format") && o.format != "json" && (o.format != "table" || o.json) ||
		o.client != "codex" && o.client != "claude" || !agentPath(o.outputDir) {
		return fail(2, errAgentInitUsage)
	}
	plan := agentPlan{Client: o.client, Applied: o.apply}
	args, err := plan.target(o)
	if err != nil {
		return fail(2, err)
	}
	plan.Directory, err = agentAbsolute(o.outputDir)
	if err != nil {
		return fail(1, errors.New("choose an existing project directory without a symlink"))
	}
	if err := plan.prepare(ctx, args); err != nil {
		return fail(1, err)
	}
	if machine {
		return output(out, stderr, plan)
	}
	if _, err := io.WriteString(out, plan.summary()); err != nil {
		return fail(1, err)
	}
	return 0
}

func agentPath(path string) bool {
	return utf8.ValidString(path) && strings.TrimSpace(path) != "" && !strings.HasPrefix(path, "-") &&
		!strings.Contains(path, "://") && !strings.HasPrefix(filepath.ToSlash(path), "//") && strings.IndexFunc(path, unicode.IsControl) < 0
}

// Cleaning link/.. can silently select a different project or policy. Check
// that the absolute spelling which will be published names the same object.
func agentAbsolute(path string) (string, error) {
	absolute, err := filepath.Abs(path)
	if err != nil || !agentPath(absolute) {
		return "", errAgentInitUsage
	}
	requested, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	resolved, err := os.Lstat(absolute)
	if err != nil || !os.SameFile(requested, resolved) {
		return "", errAgentInitUsage
	}
	return absolute, nil
}

// Build argv from a single explicit selector. Only public names or a policy
// path may enter a client file. Never serialize a profile or a policy.
func (p *agentPlan) target(o options) ([]string, error) {
	var policy *mcpserver.Policy
	args := []string{"mcp"}
	p.Next = "Review the entry and trusted lazydb on PATH, then reload the project and check tools/list."
	switch {
	case o.demo:
		args = append(args, "--demo")
		p.Next += " Ask the lazydb skill to use only MCP to count orders in the demo (expected 7)."
	case o.name != "":
		if !config.ValidPublicName(o.name) {
			return nil, errors.New("use an exact public profile name without aliases, URLs or secret references")
		}
		args = append(args, "--conn", o.name)
		p.Next += " Query can read data visible to the database role. Use --policy for narrower access."
	default:
		flag, path := "--policy", o.policyPath
		if o.discoveryPath != "" {
			flag, path = "--discovery", o.discoveryPath
		}
		// Claude Code expands environment placeholders inside args.
		if !agentPath(path) {
			return nil, errAgentInitUsage
		}
		absolute, err := agentAbsolute(path)
		if err != nil || strings.Contains(absolute, "${") {
			return nil, errors.New("use a local MCP policy path without variable expansion")
		}
		if info, err := os.Lstat(absolute); err != nil || !info.Mode().IsRegular() {
			return nil, errors.New("use an existing regular MCP policy file")
		}
		args = append(args, flag, absolute)
		if flag == "--discovery" {
			discovery, err := mcpserver.LoadDiscovery(absolute)
			if err != nil {
				return nil, err
			}
			p.Mode, p.Tools = "discovery", []string{"list_connections"}
			p.Connections = discovery.ToolScopes()
			for _, scope := range p.Connections {
				p.Tools = append(p.Tools, scope.Tools...)
			}
			slices.Sort(p.Tools)
			p.Tools = slices.Compact(p.Tools)
			p.Next += " Use list_connections to check each public name before calling a tool."
			return args, nil
		}
		policy, err = mcpserver.LoadPolicy(absolute)
		if err != nil {
			return nil, err
		}
		o.name = policy.Profile()
	}
	if !o.demo {
		cfg, err := config.LoadForImport()
		if err != nil {
			return nil, errcode.InvalidProfile.New("cannot validate saved profiles, check config.json")
		}
		i, err := cfg.Find(o.name)
		if err != nil || cfg.Connections[i].Validate() != nil {
			return nil, errcode.InvalidProfile.New("expected one valid, exact saved profile")
		}
	}
	scope := policy.ToolScope()
	p.Mode, p.Tools = scope.Mode, scope.Tools
	return args, nil
}

func (p agentPlan) summary() string {
	var b strings.Builder
	status := "Preview (repeat with --apply to create files)"
	if p.Applied {
		status = "Applied"
	}
	fmt.Fprintf(&b, "%s · %s · %s\n", status, p.Client, p.Directory)
	for _, file := range p.Files {
		fmt.Fprintf(&b, "%-14s %s\n", file.Action, file.Path)
	}
	fmt.Fprintf(&b, "\nMCP tools (%s) %v\n", p.Mode, p.Tools)
	for _, scope := range p.Connections {
		fmt.Fprintf(&b, "  %s (%s) %v\n", scope.Connection, scope.Mode, scope.Tools)
	}
	fmt.Fprintf(&b, "\n%s\n", p.MCPConfig)
	if p.Import != "" {
		fmt.Fprintln(&b, p.Import)
	}
	fmt.Fprintln(&b, p.Next)
	fmt.Fprintln(&b, p.Remove)
	return b.String()
}
