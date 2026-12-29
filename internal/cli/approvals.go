package cli

import (
	"context"
	"io"

	"github.com/lealencar/lazydb/internal/approval"
	"github.com/lealencar/lazydb/internal/mcpserver"
)

func (p printer) approvals(ctx context.Context, in io.Reader, dir string) int {
	inbox, err := approval.Listen(ctx, dir)
	if err != nil {
		return report(p.err, false, 1, err)
	}
	defer inbox.Close()
	return p.browseTerminal(ctx, in, "approvals", &approval.View{Inbox: inbox, Colors: p.colors})
}

func (o options) mcpOptions() mcpserver.ReviewOptions {
	return mcpserver.ReviewOptions{
		Directory: o.approvalDir, PolicyPath: o.policyPath, DiscoveryPath: o.discoveryPath,
		GrantID: o.grant.id, Connection: o.name, Demo: o.demo,
	}
}

func (p printer) reviewedMCP(ctx context.Context, in io.Reader, version string, o options) int {
	err := mcpserver.ServeReviewed(ctx, version, o.timeout, in, p.out, o.mcpOptions())
	if err != nil && ctx.Err() == nil {
		return report(p.err, p.machine, 1, err)
	}
	return 0
}
