package mcpserver

import (
	"context"

	"github.com/lealencar/lazydb/internal/activity"
	"github.com/lealencar/lazydb/internal/errcode"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func (p *Policy) trackCall(parent, ctx context.Context, req mcp.Request, cancel context.CancelFunc) context.Context {
	var scope activity.Scope
	if p != nil {
		scope.Profile, scope.Expiry = p.profile, p.expiresAt
		if p.grant != nil {
			scope.Task, scope.GrantID = p.grant.task, p.grant.id
		}
	}
	var tool string
	if params, _ := req.GetParams().(*mcp.CallToolParamsRaw); params != nil {
		tool = params.Name
	}
	return activity.Begin(parent, ctx, cancel, tool, scope)
}

// Only failure's closed code can cross this boundary. Never decode output
// text or forward an error supplied by a driver, tool or client.
func finishCall(ctx context.Context, response mcp.Result, failed bool) {
	var code errcode.Code
	if failed {
		code = errcode.Failed
		if result, _ := response.(*mcp.CallToolResult); result != nil {
			fields, _ := result.Meta["error"].(map[string]any)
			if c, ok := fields["code"].(errcode.Code); ok {
				code = c
			}
		}
	}
	activity.Finish(ctx, code)
}
