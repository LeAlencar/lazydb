package mcpserver

import (
	"context"

	"github.com/lealencar/lazydb/internal/audit"
	"github.com/lealencar/lazydb/internal/catalog"
	"github.com/lealencar/lazydb/internal/export"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Start before SDK validation so invalid and unknown calls get an outcome.
// The SDK detaches the request context from the CLI session.
func auditCall(parent context.Context, req mcp.Request) *audit.Operation {
	session := audit.FromContext(parent)
	if session == nil {
		return nil
	}
	params, _ := req.GetParams().(*mcp.CallToolParamsRaw)
	var name string
	if params != nil {
		name = params.Name
	}
	return session.Tool(name)
}

// Count the typed collection before the SDK serializes it. Never parse
// protocol output or pass it to the audit package.
func auditResult(ctx context.Context, result any) {
	op := audit.FromContext(ctx)
	if op == nil {
		return
	}
	switch r := result.(type) {
	case connectionList:
		op.Result(len(r.Connections), false)
	case reportList:
		op.Result(len(r.Reports), false)
	case reportDescription:
		op.Result(len(r.Parameters), false)
	case export.Summary:
		op.Result(r.RowCount, r.Truncated)
	case queryResult:
		op.Result(r.RowCount, r.Truncated)
	case schemaList:
		op.Result(len(r.Schemas), r.Truncated)
	case tableList:
		op.Result(len(r.Tables), r.Truncated)
	case description:
		op.Result(len(r.Columns), false)
	case catalog.Focused:
		op.Result(len(r.Tables), r.Truncated)
	case sessionSnapshot:
		op.Result(len(r.Tables), r.Truncated)
	case sessionDelta:
		op.Result(r.Count(), r.Truncated)
	case catalog.GlossaryResult:
		op.Result(len(r.Matches), r.Truncated)
	case catalog.Snapshot:
		op.Result(len(r.Tables), r.Truncated)
	case catalog.JoinResult:
		op.Result(len(r.Paths), r.Truncated)
	}
}
