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
	budget := taskReservation(ctx)
	if op == nil && budget == nil {
		return
	}
	record := func(count int, truncated bool) {
		op.Result(count, truncated)
		if budget != nil && budget.held.Rows > 0 {
			budget.rows = int64(count)
		}
	}
	switch r := result.(type) {
	case connectionList:
		record(len(r.Connections), false)
	case reportList:
		record(len(r.Reports), false)
	case reportDescription:
		record(len(r.Parameters), false)
	case export.Summary:
		record(r.RowCount, r.Truncated)
	case queryResult:
		record(r.RowCount, r.Truncated)
	case schemaList:
		record(len(r.Schemas), r.Truncated)
	case tableList:
		record(len(r.Tables), r.Truncated)
	case description:
		record(len(r.Columns), false)
	case catalog.Focused:
		record(len(r.Tables), r.Truncated)
	case sessionSnapshot:
		record(len(r.Tables), r.Truncated)
	case sessionDelta:
		record(r.Count(), r.Truncated)
	case catalog.GlossaryResult:
		record(len(r.Matches), r.Truncated)
	case catalog.Snapshot:
		record(len(r.Tables), r.Truncated)
	case catalog.JoinResult:
		record(len(r.Paths), r.Truncated)
	}
}
