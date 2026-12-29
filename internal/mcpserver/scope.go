package mcpserver

import (
	"maps"
	"slices"
)

// ToolScope is the public part of a policy needed for offline client setup.
// Omit profile names, report definitions, catalog contents and output paths.
type ToolScope struct {
	Connection string   `json:"connection,omitempty"`
	Mode       string   `json:"mode"`
	Tools      []string `json:"tools"`
}

func (p *Policy) ToolScope() ToolScope {
	if p == nil {
		return ToolScope{Mode: "database-role", Tools: GrantTools()}
	}
	tools := make([]string, 0, len(p.tools))
	tools = slices.AppendSeq(tools, maps.Keys(p.tools))
	slices.Sort(tools)
	return ToolScope{Mode: p.mode, Tools: tools}
}

// ToolScopes mirrors list_connections without starting a session or opening
// any reports, profiles or databases.
func (d *Discovery) ToolScopes() []ToolScope {
	scopes := []ToolScope{}
	for _, name := range slices.Sorted(maps.Keys(d.grants)) {
		p := d.grants[name]
		if p.CheckExpiry() != nil || len(p.tools) == 0 {
			continue
		}
		scope := p.ToolScope()
		scope.Connection = name
		scopes = append(scopes, scope)
	}
	return scopes
}
