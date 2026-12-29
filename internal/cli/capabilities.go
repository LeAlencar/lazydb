package cli

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/errcode"
	"github.com/lealencar/lazydb/internal/mcpserver"
	"github.com/lealencar/lazydb/internal/plan"
	"github.com/spf13/pflag"
)

var errCapabilitiesUsage = errors.New("use lazydb capabilities --json with at most one of --demo, --conn NAME, --policy FILE, --discovery FILE or --grant ID. See lazydb help capabilities --json")

type capabilityInfo struct {
	SchemaVersion      int                    `json:"schema_version"`
	Version            string                 `json:"version"`
	Offline            bool                   `json:"offline"`
	DatabasePrivileges string                 `json:"database_privileges"`
	ScopedHelp         string                 `json:"scoped_help"`
	CLI                cliSupport             `json:"cli"`
	Target             *capabilityTarget      `json:"target,omitempty"`
	MCP                mcpserver.Capabilities `json:"mcp"`
}

type cliSupport struct {
	Commands           []string `json:"commands"`
	Drivers            []string `json:"drivers"`
	ExplainDrivers     []string `json:"explain_drivers"`
	QueryPagingDrivers []string `json:"query_paging_drivers"`
	QueryReadOnly      bool     `json:"query_read_only"`
	QueryDefaultLimit  int      `json:"query_default_limit"`
	QueryMaxLimit      int      `json:"query_max_limit"`
	PageMaxLimit       int      `json:"page_max_limit"`
	ReportFormats      []string `json:"report_formats"`
}

type capabilityTarget struct {
	Source      string `json:"source"`
	Driver      string `json:"driver"`
	Explain     *bool  `json:"explain,omitempty"`
	QueryPaging *bool  `json:"query_paging,omitempty"`
}

// The installed CLI is independent of any MCP launcher restrictions.
func builtinSupport() cliSupport {
	c := cliSupport{
		QueryReadOnly: true, QueryDefaultLimit: defaultLimit, QueryMaxLimit: maxQueryLimit,
		PageMaxLimit: db.MaxPageSize, ReportFormats: reportFormats,
	}
	for _, cmd := range commands {
		if !slices.Contains(c.Commands, cmd.Name) {
			c.Commands = append(c.Commands, cmd.Name)
		}
	}
	for _, driver := range driverInfo() {
		if !driver.Available {
			continue
		}
		c.Drivers = append(c.Drivers, driver.ID)
		if plan.CheckDriver(driver.ID) == nil {
			c.ExplainDrivers = append(c.ExplainDrivers, driver.ID)
		}
		if db.SupportsQueryPaging(driver.ID) {
			c.QueryPagingDrivers = append(c.QueryPagingDrivers, driver.ID)
		}
	}
	return c
}

func (o options) capabilityTarget() (*capabilityTarget, error) {
	if !o.demo && o.name == "" {
		return nil, nil
	}
	target := &capabilityTarget{Source: "demo", Driver: "sqlite"}
	if !o.demo {
		invalid := errcode.InvalidProfile.New("cannot validate selected profile")
		cfg, err := config.Load()
		if err != nil {
			return nil, invalid
		}
		index, err := cfg.ResolveConnection(o.name)
		if err != nil || cfg.Connections[index].Validate() != nil {
			return nil, invalid
		}
		c := cfg.Connections[index]
		target.Source = "profile"
		// A full URL source overrides any legacy driver hint. Never read
		// its contents or assume the default PostgreSQL driver.
		if c.Env != "" || c.Keyring != "" || c.SecretRef != "" {
			target.Driver = "unknown"
			return target, nil
		}
		target.Driver = c.Engine().ID
	}
	target.Explain = new(plan.CheckDriver(target.Driver) == nil)
	target.QueryPaging = new(db.SupportsQueryPaging(target.Driver))
	return target, nil
}

func (o options) capabilities(ctx context.Context, f *pflag.FlagSet, duplicate, version string, out, stderr io.Writer) int {
	selectors := 0
	invalid := f.NArg() != 1 || duplicate != "" || o.timeout <= 0
	f.Visit(func(flag *pflag.Flag) {
		switch flag.Name {
		case "demo", "conn", "policy", "discovery", "grant":
			selectors++
			if flag.Value.String() == "" || flag.Name == "demo" && !o.demo {
				invalid = true
			}
		case "require-approval", "timeout", "json", "format":
		default:
			invalid = true
		}
	})
	if invalid || selectors > 1 || o.policyPath == "-" || o.discoveryPath == "-" ||
		f.Changed("require-approval") && (o.approvalDir == "" || selectors != 1) ||
		f.Changed("format") && o.format != "json" || f.Changed("json") && !o.json {
		return report(stderr, true, 2, errCapabilitiesUsage)
	}
	target, err := o.capabilityTarget()
	if err != nil {
		return report(stderr, true, 2, err)
	}
	mcp, err := mcpserver.InspectCapabilities(ctx, o.timeout, o.mcpOptions())
	if ctx.Err() != nil {
		return report(stderr, true, 1, ctx.Err())
	}
	if err != nil {
		return report(stderr, true, 2, err)
	}
	info := capabilityInfo{
		SchemaVersion: 1, Version: version, Offline: true, DatabasePrivileges: "unknown",
		ScopedHelp: scopedHelpSyntax, CLI: builtinSupport(), Target: target, MCP: mcp,
	}
	if err := json.NewEncoder(out).Encode(info); err != nil {
		return report(stderr, true, 1, errors.New("cannot write capabilities to stdout"))
	}
	return 0
}
