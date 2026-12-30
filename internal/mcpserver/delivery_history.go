package mcpserver

import (
	"context"
	"sync"

	"github.com/lealencar/lazydb/internal/export"
	"github.com/lealencar/lazydb/internal/receipts"
)

type historyKey struct{}

type reportHistory struct {
	keep int
	warn func()
}

// WithReportHistory is an operator setting on the server's parent context.
// No tool can enable it, query it or change an existing grant.
func WithReportHistory(ctx context.Context, keep int, warn func()) context.Context {
	return context.WithValue(ctx, historyKey{}, reportHistory{keep, sync.OnceFunc(warn)})
}

type pendingHistoryKey struct{}
type pendingHistory struct {
	receipts.Delivery
	identity string
}

func beginHistory(ctx, parent context.Context) context.Context {
	if _, ok := parent.Value(historyKey{}).(reportHistory); !ok {
		return ctx
	}
	return context.WithValue(ctx, pendingHistoryKey{}, new(pendingHistory))
}

// Only the file writer stages an event. A recovered response never passes
// through here, including after history is cleared or retention is enabled.
func stageHistory(ctx context.Context, p *Policy, report, id string, s export.Summary) {
	h, _ := ctx.Value(pendingHistoryKey{}).(*pendingHistory)
	if h != nil && s.Metadata != nil {
		h.identity = id
		h.Delivery = receipts.Delivery{Source: "mcp", Profile: p.profile, Report: report,
			Formats: p.output.Formats, RowCount: s.RowCount, Metadata: *s.Metadata}
	}
}

// Called after authorization, SDK output validation, budget settlement,
// recovery commit and audit. History failure cannot undo an accepted export.
func finishHistory(ctx, parent context.Context, p *Policy) {
	h, _ := ctx.Value(pendingHistoryKey{}).(*pendingHistory)
	if h == nil || h.identity == "" || p.interrupted(ctx) != nil {
		return
	}
	settings := parent.Value(historyKey{}).(reportHistory)
	if h.Save(ctx, settings.keep, h.identity) != nil {
		settings.warn()
	}
}
