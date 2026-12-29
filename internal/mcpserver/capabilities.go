package mcpserver

import (
	"context"
	"maps"
	"slices"
	"time"

	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/errcode"
)

// Capabilities contains only public names and effective restrictions. Never
// serialize a Policy, grant record, profile, report template or review request.
type Capabilities struct {
	Source           string   `json:"source"`
	Tools            []string `json:"tools"`
	RequiresApproval []string `json:"requires_approval"`
	capabilityScope
	Connections []connectionCapabilities `json:"connections,omitzero"`
}

type connectionCapabilities struct {
	publicConnection
	capabilityScope
}

type capabilityScope struct {
	Mode      string            `json:"mode,omitempty"`
	ExpiresAt string            `json:"expires_at,omitempty"`
	Limits    capabilityLimits  `json:"limits"`
	Output    *capabilityOutput `json:"output,omitempty"`
}

type capabilityLimits struct {
	TimeoutMS        float64 `json:"timeout_ms"`
	DefaultLimit     int     `json:"default_limit,omitempty"`
	MaxLimit         int     `json:"max_limit,omitempty"`
	MaxResultBytes   int64   `json:"max_result_bytes"`
	MaxCombinedBytes int64   `json:"max_combined_bytes,omitempty"`
}

type capabilityOutput struct {
	Formats  []string `json:"formats"`
	Masked   bool     `json:"masked"`
	MaxRows  int      `json:"max_rows"`
	MaxBytes int64    `json:"max_bytes"`
}

// InspectCapabilities takes a snapshot of the tools a launcher would expose.
// The CLI handles explicit --conn selection. Policy and grant profiles must
// instead match exactly, and discovery never consults the profile inventory.
func InspectCapabilities(ctx context.Context, timeout time.Duration, o ReviewOptions) (Capabilities, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel() // Stop any grant monitor as soon as inspection ends.
	var reviews *reviewSession
	var err error
	if o.Directory != "" {
		reviews, err = o.newSession(ctx)
		if err != nil {
			return Capabilities{}, err
		}
	}

	c := Capabilities{Source: "default", RequiresApproval: []string{}}
	var p *Policy
	switch {
	case o.DiscoveryPath != "":
		d, err := LoadDiscovery(o.DiscoveryPath)
		if err != nil {
			return Capabilities{}, err
		}
		c.Source = "discovery"
		err = d.withWorkspaces(ctx, reviews, func(ws workspaces) error {
			c.Connections = []connectionCapabilities{}
			union := map[string]bool{"list_connections": true}
			for _, conn := range ws.publicConnections().Connections {
				scope := ws[conn.Name].policy.capabilityScope(timeout, conn.Tools)
				c.Connections = append(c.Connections, connectionCapabilities{conn, scope})
				for _, name := range conn.Tools {
					union[name] = true
				}
			}
			c.Tools = slices.Sorted(maps.Keys(union))
			return ctx.Err()
		})
		if err != nil {
			return Capabilities{}, err
		}
	case o.GrantID != "":
		c.Source = "grant"
		p, err = loadGrant(ctx, o.GrantID, reviews)
	case o.PolicyPath != "":
		c.Source = "policy"
		p, err = LoadPolicy(o.PolicyPath)
	default:
		c.Tools = defaultTools()
		slices.Sort(c.Tools)
	}
	if err != nil {
		return Capabilities{}, err
	}
	if p != nil {
		w := workspace{policy: p}
		_, bound, err := w.profile()
		if err != nil {
			return Capabilities{}, errcode.InvalidProfile.New("cannot validate MCP profile")
		}
		p = bound
		reports, err := p.loadReports()
		if err != nil {
			return Capabilities{}, err
		}
		defer reports.close()
		c.Tools = slices.AppendSeq([]string{}, maps.Keys(p.tools))
		slices.Sort(c.Tools)
	}
	c.capabilityScope = p.capabilityScope(timeout, c.Tools)
	if c.Source == "discovery" {
		// The shared tool schema has no default. Each connection applies its own.
		c.Mode, c.Limits.DefaultLimit = "", 0
	}
	if reviews != nil {
		for _, name := range c.Tools {
			if needsReview(name) {
				c.RequiresApproval = append(c.RequiresApproval, name)
			}
		}
	}
	if err := p.CheckExpiry(); err != nil {
		return Capabilities{}, err
	}
	return c, ctx.Err()
}

func (p *Policy) capabilityScope(timeout time.Duration, tools []string) capabilityScope {
	s := capabilityScope{Mode: "database-role"}
	s.Limits.TimeoutMS = float64(p.callTimeout(timeout)) / float64(time.Millisecond)
	s.Limits.MaxResultBytes, _ = p.resultLimit(0)
	for _, name := range tools {
		switch name {
		case "query", "schemas", "tables", "context":
			s.Limits.DefaultLimit = p.rowLimit(defaultToolLimit)
			s.Limits.MaxLimit = p.rowLimit(db.MaxPageSize)
		}
	}
	if p == nil {
		return s
	}
	s.Mode = p.mode
	if p.expiresAt != nil {
		s.ExpiresAt = p.expiresAt.UTC().Format(time.RFC3339Nano)
	}
	if o := p.output; o != nil {
		s.Output = &capabilityOutput{Formats: slices.Clone(o.Formats), Masked: true, MaxRows: o.MaxRows, MaxBytes: o.MaxBytes}
		if p.limits.MaxBytes != nil {
			s.Limits.MaxCombinedBytes = *p.limits.MaxBytes
		}
	}
	return s
}
