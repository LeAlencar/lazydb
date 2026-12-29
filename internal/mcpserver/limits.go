package mcpserver

import (
	"context"
	"math"
	"regexp"
	"time"

	"github.com/lealencar/lazydb/internal/errcode"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	defaultToolLimit = 20
	maxReportRows    = 1_000_000
	maxReportBytes   = 256 << 20
	errExpired       = toolError("MCP policy expired")
	errOutputLimit   = toolError("result exceeds policy byte limit, request less data")
)

// Only omitted fields are nil. An explicit zero must never disable a bound.
type executionLimits struct {
	TimeoutMS *int64 `toml:"timeout_ms"`
	MaxRows   *int   `toml:"max_rows"`
	MaxBytes  *int64 `toml:"max_bytes"`
}

// time.Parse alone accepts one-digit hours and normalizes some invalid offsets.
var expiryFormat = regexp.MustCompile(`^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(\.\d{1,9})?(Z|[+-]([01]\d|2[0-3]):[0-5]\d)$`)

func (p *Policy) configureLimits(file policyFile) error {
	l := file.Limits
	if l.TimeoutMS != nil && (*l.TimeoutMS < 1 || *l.TimeoutMS > math.MaxInt64/int64(time.Millisecond)) ||
		l.MaxRows != nil && (*l.MaxRows < 1 || *l.MaxRows > maxReportRows) ||
		l.MaxBytes != nil && (*l.MaxBytes < 1 || *l.MaxBytes > maxReportBytes) {
		return errPolicy
	}
	p.limits = l
	if file.ExpiresAt != nil {
		expiry, err := time.Parse(time.RFC3339, *file.ExpiresAt)
		if err != nil || !expiryFormat.MatchString(*file.ExpiresAt) {
			return errPolicy
		}
		p.expiresAt = &expiry
	}
	return nil
}

// CheckExpiry authorizes against the live record as well as the absolute
// deadline. Never rely on a background poll alone to release a result.
func (p *Policy) CheckExpiry() error {
	if p != nil && p.grant != nil && !p.grant.active() {
		return errGrant
	}
	if p != nil && p.expiresAt != nil && !time.Now().Before(*p.expiresAt) {
		return errcode.PermissionDenied.Wrap(errExpired)
	}
	return nil
}

func (p *Policy) callTimeout(timeout time.Duration) time.Duration {
	if p != nil && p.limits.TimeoutMS != nil {
		return min(timeout, time.Duration(*p.limits.TimeoutMS)*time.Millisecond)
	}
	return timeout
}

// OperationContext bounds connection setup and each tool call independently.
// The absolute expiry is shared across calls, including page continuations.
func (p *Policy) OperationContext(ctx context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	if p == nil {
		return context.WithTimeout(ctx, timeout)
	}
	deadline := time.Now().Add(p.callTimeout(timeout))
	if p.expiresAt != nil && p.expiresAt.Before(deadline) {
		deadline = *p.expiresAt
	}
	ctx, cancel := context.WithDeadline(ctx, deadline)
	if p.grant == nil {
		return ctx, cancel
	}
	stop := context.AfterFunc(p.grant.ctx, cancel)
	return ctx, func() {
		stop()
		cancel()
	}
}

func (p *Policy) rowLimit(n int) int {
	if p != nil && p.limits.MaxRows != nil {
		return min(n, *p.limits.MaxRows)
	}
	return n
}

// The SDK and a driver may finish work after a deadline, even before the
// timer goroutine has run. Check the actual time on admission and on return.
func (p *Policy) interrupted(ctx context.Context) *mcp.CallToolResult {
	if p.HasTaskBudget() && !time.Now().Before(*p.expiresAt) {
		return grantBudgetFailure("time_exhausted")
	}
	if err := p.CheckExpiry(); err == errGrant {
		return failure(errInactive, errcode.PermissionDenied)
	} else if err != nil {
		return failure(errExpired, errcode.PermissionDenied)
	}
	if ctx.Err() == context.Canceled {
		return failure("database operation cancelled", errcode.Cancelled)
	}
	if deadline, ok := ctx.Deadline(); ctx.Err() == context.DeadlineExceeded || ok && !time.Now().Before(deadline) {
		r := failure("database operation timed out", errcode.Timeout)
		r.Meta["error"] = errcode.Diagnose(context.DeadlineExceeded, "").Fields()
		return r
	}
	return nil
}

// Only the JSON counts against the built-in ceiling. Files and JSON share
// the optional policy budget, so the remaining allowance can be zero.
func (p *Policy) resultLimit(fileBytes int64) (int64, toolError) {
	if p != nil && p.limits.MaxBytes != nil && *p.limits.MaxBytes-fileBytes < maxBytes {
		return *p.limits.MaxBytes - fileBytes, errOutputLimit
	}
	return maxBytes, errTooLarge
}
