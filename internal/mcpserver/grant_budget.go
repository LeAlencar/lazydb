package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/lealencar/lazydb/internal/errcode"
	"github.com/lealencar/lazydb/internal/export"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// GrantBudget is optional. Zero fields are omitted, never a persisted limit.
type GrantBudget struct {
	Calls   int64 `json:"calls,omitempty"`
	Rows    int64 `json:"rows,omitempty"`
	Bytes   int64 `json:"bytes,omitempty"`
	Exports int64 `json:"exports,omitempty"`
}

func (b *GrantBudget) valid(writesFiles bool) bool {
	return b == nil || *b != (GrantBudget{}) && b.Calls >= 0 && b.Rows >= 0 &&
		b.Bytes >= 0 && b.Exports >= 0 && (writesFiles || b.Exports == 0)
}

func (b GrantBudget) minus(held GrantBudget) GrantBudget {
	return GrantBudget{
		Calls: b.Calls - held.Calls, Rows: b.Rows - held.Rows,
		Bytes: b.Bytes - held.Bytes, Exports: b.Exports - held.Exports,
	}
}

// GrantRemaining reports zero for exhausted limits and omits unbounded ones.
// Time is the grant's original wall-clock lifetime, including idle time.
type GrantRemaining struct {
	TimeMS  int64  `json:"time_ms"`
	Calls   *int64 `json:"calls,omitempty"`
	Rows    *int64 `json:"rows,omitempty"`
	Bytes   *int64 `json:"bytes,omitempty"`
	Exports *int64 `json:"exports,omitempty"`
}

func (a *grantAccount) remaining(left GrantBudget) *GrantRemaining {
	r := &GrantRemaining{TimeMS: max(0, time.Until(a.expires).Milliseconds())}
	if a.limits.Calls > 0 {
		r.Calls = &left.Calls
	}
	if a.limits.Rows > 0 {
		r.Rows = &left.Rows
	}
	if a.limits.Bytes > 0 {
		r.Bytes = &left.Bytes
	}
	if a.limits.Exports > 0 {
		r.Exports = &left.Exports
	}
	return r
}

func (g *Grant) readRemaining() error {
	if a := g.account(); a != nil {
		left, err := a.update(context.Background(), nil)
		if err != nil {
			return err
		}
		g.Remaining = a.remaining(left)
	}
	return nil
}

func (p *Policy) HasTaskBudget() bool {
	return p != nil && p.grant != nil && p.grant.account != nil
}

type grantReservationKey struct{}

// One reservation belongs to one SDK handler and its enclosing middleware.
// Only the balance is shared. A lost handler cannot cause a later refund.
type grantReservation struct {
	account  *grantAccount
	held     GrantBudget
	left     GrantBudget
	rows     int64
	reason   string
	admitted bool
}

func taskReservation(ctx context.Context) *grantReservation {
	r, _ := ctx.Value(grantReservationKey{}).(*grantReservation)
	return r
}

// Reserve after SDK validation but before review, provider or database work.
// Do not debit a call if any applicable allowance is already spoken for.
func (r *grantReservation) reserve(ctx context.Context, p *Policy, args any) error {
	limit := pageLimit(args)
	var rows, exports int64
	if limit != nil {
		rows = int64(*limit)
	} else if p.writesFiles() {
		// Explicit recovery cannot execute SQL or publish new files.
		// It needs call and response bytes even after the last export.
		request, ok := args.(interface{ receiptOnly() bool })
		if !ok || !request.receiptOnly() {
			rows, exports = int64(p.output.MaxRows), 1
		}
	}
	caps := r.account.limits
	left, err := r.account.update(ctx, func(left *GrantBudget) error {
		switch {
		case caps.Calls > 0 && left.Calls == 0:
			r.reason = "calls_exhausted"
		case caps.Exports > 0 && exports > 0 && left.Exports == 0:
			r.reason = "exports_exhausted"
		case caps.Rows > 0 && rows > 0 && left.Rows == 0:
			r.reason = "rows_exhausted"
		case caps.Bytes > 0 && left.Bytes == 0:
			r.reason = "bytes_exhausted"
		default:
			r.held = GrantBudget{
				Calls: min(1, left.Calls), Exports: min(exports, left.Exports),
				Rows: min(rows, left.Rows), Bytes: min(*p.limits.MaxBytes, left.Bytes),
			}
			*left = left.minus(r.held)
		}
		return nil
	})
	if err != nil {
		r.reason = "accounting_unavailable"
		return errInactive
	}
	r.left = left
	if r.reason != "" {
		return errInactive
	}
	r.admitted = true
	if r.held.Rows > 0 {
		r.rows = -1 // Require a typed count before accepting a result.
	}
	if limit != nil && r.held.Rows > 0 {
		*limit = int(r.held.Rows)
	}
	if p.interrupted(ctx) != nil {
		return errInactive
	}
	return nil
}

// Approval and execution use the same reduced bounds. Never mutate shared
// policies, including those cached in a reviewed workspace.
func (r *grantReservation) effective(p *Policy) *Policy {
	if r == nil {
		return p
	}
	next := *p
	if r.held.Bytes > 0 {
		next.limits.MaxBytes = &r.held.Bytes
	}
	if p.output != nil {
		out := *p.output
		if r.held.Rows > 0 {
			out.MaxRows = int(r.held.Rows)
		}
		out.MaxBytes = *next.limits.MaxBytes
		next.output = &out
	}
	return &next
}

func grantBudgetFailure(reason string) *mcp.CallToolResult {
	result := failure("MCP task budget unavailable", errcode.PermissionDenied)
	result.Meta["error"].(map[string]any)["reason"] = reason
	return result
}

// A successful settlement is the handoff point, before any data or receipt
// goes to the transport. A later disconnect must not restore allowance.
func (r *grantReservation) settle(ctx context.Context, p *Policy, result *mcp.CallToolResult, pending *export.PendingReport) *mcp.CallToolResult {
	if !r.admitted && !result.IsError {
		return grantBudgetFailure("accounting_unavailable")
	}
	if r.admitted {
		refund := r.held
		if !result.IsError {
			data, ok := result.StructuredContent.(json.RawMessage)
			if !ok || pending.Bytes < 0 {
				return grantBudgetFailure("accounting_unavailable")
			}
			if recoveredExport(ctx) == nil {
				if r.rows < 0 || r.rows > r.held.Rows {
					return grantBudgetFailure("accounting_unavailable")
				}
				refund.Rows -= r.rows
				refund.Exports = 0
			}
			if r.held.Bytes > 0 {
				refund.Bytes -= pending.Bytes + int64(len(data))
				if refund.Bytes < 0 {
					return grantBudgetFailure("accounting_unavailable")
				}
			}
		} else {
			// A rejected receipt must lose its files before another process
			// can spend the same export allowance.
			err := pending.Discard()
			*pending = export.PendingReport{}
			if err != nil {
				return failure("could not clean up report files", errcode.Failed)
			}
			if errors.Is(result.GetError(), errOutputLimit) && r.held.Bytes > 0 && r.held.Bytes < *p.limits.MaxBytes {
				r.reason = "bytes_exhausted"
			}
		}
		// Even on cancellation, return unused output allowances. Calls
		// remain charged. Re-read under lock, including for exact fits.
		left, err := r.account.update(context.WithoutCancel(ctx), func(left *GrantBudget) error {
			// Even if every other caller refunded everything, our own
			// reservation must still be missing from the balance.
			if !left.within(r.account.limits.minus(r.held)) {
				return errGrantStore
			}
			left.Rows += refund.Rows
			left.Bytes += refund.Bytes
			left.Exports += refund.Exports
			return nil
		})
		if err != nil {
			return grantBudgetFailure("accounting_unavailable")
		}
		r.left = left
	}
	if stopped := p.interrupted(ctx); stopped != nil {
		return stopped
	}
	if r.reason != "" {
		result = grantBudgetFailure(r.reason)
	}
	if (r.admitted || r.reason != "") && r.reason != "accounting_unavailable" {
		if result.Meta == nil {
			result.Meta = mcp.Meta{}
		}
		result.Meta["remaining"] = r.account.remaining(r.left)
	}
	return result
}
