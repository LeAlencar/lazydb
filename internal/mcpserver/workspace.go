package mcpserver

import (
	"context"
	"sync"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/errcode"
)

// A workspace is private to one grant in one session. The gate serializes
// first use only. Independent calls can run and be cancelled concurrently.
type workspace struct {
	review  *reviewBinding
	policy  *Policy
	reports *reportService
	exports sync.RWMutex
	gate    chan struct{}
	closed  bool
	target  tools
}

func (w *workspace) open(ctx context.Context) (tools, error) {
	select {
	case w.gate <- struct{}{}:
		defer func() { <-w.gate }()
	case <-ctx.Done():
		return tools{}, ctx.Err()
	}
	if w.closed || ctx.Err() != nil || w.policy.CheckExpiry() != nil {
		return tools{}, errcode.PermissionDenied.Wrap(errDenied)
	}
	if call := trackedExport(ctx); call != nil && call.record.Receipt != nil {
		return tools{policy: call.bound, reports: w.reports}, nil
	}
	if w.target.pool != nil {
		return w.target, nil
	}
	if w.review != nil && w.review.demo {
		pool, err := db.Open(ctx, db.DemoDSN, true)
		if err != nil {
			return tools{}, errcode.ConnectionFailed.Wrap(toolError("cannot open MCP database target"))
		}
		w.target = newTools(pool, w.policy, w.reports)
		return w.target, nil
	}
	c, bound, err := w.profile()
	if err != nil || ctx.Err() != nil || bound.CheckExpiry() != nil {
		return tools{}, errcode.PermissionDenied.Wrap(errDenied)
	}
	dsn, err := c.ResolveDSNContext(ctx)
	if err != nil || dsn == "" || ctx.Err() != nil || bound.CheckExpiry() != nil {
		return tools{}, errcode.PermissionDenied.Wrap(errDenied)
	}
	pool, err := db.OpenWithSSH(ctx, dsn, true, c.SSH)
	if err != nil {
		return tools{}, errcode.ConnectionFailed.Wrap(toolError("cannot open MCP database target"))
	}
	if ctx.Err() != nil || bound.CheckExpiry() != nil {
		pool.Close()
		return tools{}, errcode.PermissionDenied.Wrap(errDenied)
	}
	bound, err = bound.WithContextTarget(pool, &c, dsn)
	if err != nil {
		pool.Close()
		return tools{}, errcode.PermissionDenied.Wrap(errDenied)
	}
	w.target = newTools(pool, bound, w.reports)
	return w.target, nil
}

func (w *workspace) profile() (config.Connection, *Policy, error) {
	cfg, err := config.Load()
	if err != nil {
		return config.Connection{}, nil, errDenied
	}
	index, err := cfg.Find(w.policy.profile)
	if err != nil {
		return config.Connection{}, nil, errDenied
	}
	c := cfg.Connections[index]
	bound, err := w.policy.WithProfile(c)
	if err != nil || w.review != nil && !w.review.matches(c) {
		return config.Connection{}, nil, errDenied
	}
	return c, bound, nil
}

func (w *workspace) close() {
	w.gate <- struct{}{}
	w.closed = true
	pool := w.target.pool
	w.target = tools{}
	<-w.gate
	if pool != nil {
		pool.Close() // Interrupt blocked SSH I/O before waiting for calls.
	}
	// Keep the directory pinned until late denials discard pending files.
	w.exports.Lock()
	defer w.exports.Unlock()
	w.reports.close()
}

// One public schema serves several grants. The SDK checks 1..200, so zero
// here means omitted. Apply the selected grant before any database work.
func (p *Policy) applyLimit(args any) bool {
	limit := pageLimit(args)
	if limit == nil {
		return true
	}
	if *limit == 0 {
		*limit = p.rowLimit(defaultToolLimit)
	}
	return *limit <= p.rowLimit(db.MaxPageSize)
}

func pageLimit(args any) *int {
	switch a := args.(type) {
	case *page:
		return &a.Limit
	case *tableArgs:
		return &a.Limit
	case *contextArgs:
		return &a.Limit
	case *queryArgs:
		return &a.Limit
	default:
		return nil
	}
}
