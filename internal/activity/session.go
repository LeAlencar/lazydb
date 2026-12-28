package activity

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"sync"
	"time"

	"github.com/lealencar/lazydb/internal/errcode"
)

const (
	Environment = "LAZYDB_ACTIVITY"
	Running     = "running"
	Review      = "pending review"
	Requested   = "cancel requested"
	poll        = 250 * time.Millisecond
	heartbeat   = 2 * time.Second
	maxTracked  = 512
)

type sessionKey struct{}
type callKey struct{}

type session struct {
	id, target string
	lastBeat   time.Time // publisher goroutine only
	mu         sync.Mutex
	calls      map[string]*call
}

type call struct {
	session   *session
	record    Record
	receipt   Receipt
	cancel    context.CancelFunc
	published string
}

// Profile shortens the fingerprint used by the private audit log. A direct
// connection never passes through this function, even in hashed form.
func Profile(name string) string {
	sum := sha256.Sum256([]byte(name))
	return "#" + hex.EncodeToString(sum[:6])
}

// Start is called only at the stdio boundary. No monitor or file is created
// by default. A failed opt-in must not change the server's policy or output.
func Start(ctx context.Context, profile string, demo, discovery bool) (context.Context, func(), error) {
	if os.Getenv(Environment) != "1" {
		return ctx, func() {}, nil
	}
	s := &session{id: rand.Text(), target: "direct", calls: make(map[string]*call)}
	switch {
	case discovery:
		s.target = "discovery"
	case profile != "":
		s.target = Profile(profile)
	case demo:
		s.target = "demo"
	}
	if err := s.flush(false); err != nil {
		return ctx, func() {}, errStore
	}
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(poll)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				_ = s.flush(true)
				return
			case <-ticker.C:
				s.mu.Lock()
				idle := len(s.calls) == 0
				s.mu.Unlock()
				if !idle || time.Since(s.lastBeat) >= heartbeat {
					_ = s.flush(false)
				}
			}
		}
	}()
	return context.WithValue(ctx, sessionKey{}, s), func() { close(stop); <-done }, nil
}

type Scope struct {
	Profile, Task, GrantID string
	Expiry                 *time.Time
}

// Begin accepts only public grant metadata and a tool name. Keep SQL, MCP
// arguments, error text and protocol request IDs outside this package.
func Begin(parent, ctx context.Context, cancel context.CancelFunc, tool string, scope Scope) context.Context {
	s, _ := parent.Value(sessionKey{}).(*session)
	if s == nil {
		return ctx
	}
	switch tool {
	case "list_connections", "ping", "schemas", "tables", "describe", "context", "join", "query", "list_reports", "describe_report", "run_report", "propose_export":
	default:
		tool = "unknown"
	}
	target, task := s.target, scope.Task
	if scope.Profile != "" {
		target = Profile(scope.Profile)
	}
	if task == "" {
		task = "MCP-" + s.id[:6]
	}
	r := Record{ID: rand.Text(), Session: s.id, Task: task, Target: target, Tool: tool, GrantID: scope.GrantID, Started: time.Now(), Status: Running}
	if scope.Expiry != nil {
		r.Expires = *scope.Expiry
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.calls) >= maxTracked {
		return ctx
	}
	c := &call{session: s, record: r, cancel: cancel}
	s.calls[r.ID] = c
	return context.WithValue(ctx, callKey{}, c)
}

// CallID lets a private inbox match a public row without publishing the
// review nonce, protocol request ID or any part of the operation.
func CallID(ctx context.Context) string {
	if c, _ := ctx.Value(callKey{}).(*call); c != nil {
		return c.record.ID
	}
	return ""
}

// StageReceipt takes counts only. The middleware may still reject the
// encoded result and remove the files after the exporter returns.
func StageReceipt(ctx context.Context, receipt Receipt) {
	c, _ := ctx.Value(callKey{}).(*call)
	if c == nil || (c.record.Tool != "run_report" && c.record.Tool != "propose_export") {
		return
	}
	c.session.mu.Lock()
	defer c.session.mu.Unlock()
	c.receipt = receipt
}

// PendingReview is the optional handoff for a local approval gate. A call
// stays running unless a gate explicitly reports that it is waiting.
func PendingReview(ctx context.Context, waiting bool) {
	c, _ := ctx.Value(callKey{}).(*call)
	if c == nil {
		return
	}
	c.session.mu.Lock()
	defer c.session.mu.Unlock()
	if c.record.Ended.IsZero() {
		c.record.Status = Running
		if waiting {
			c.record.Status = Review
		}
	}
}

// Finish records what the middleware actually returned. A late context
// cancellation must not turn a successful or denied call into a cancellation.
func Finish(ctx context.Context, code errcode.Code) {
	c, _ := ctx.Value(callKey{}).(*call)
	if c == nil {
		return
	}
	c.session.mu.Lock()
	defer c.session.mu.Unlock()
	c.cancel = nil
	c.record.Ended = time.Now()
	switch code {
	case "":
		c.record.Status = "ok"
		c.record.Receipt = c.receipt
	case errcode.Cancelled, errcode.Timeout:
		c.record.Status = string(code)
	case errcode.PermissionDenied:
		c.record.Status = "denied"
	default:
		c.record.Status = "error"
	}
}

// Publish a batch off the request path. Never hold the request lock across
// filesystem I/O. Only retire changes acknowledged by this transaction.
func (s *session) flush(closing bool) error {
	// Re-publish live calls on heartbeats in case another process pruned
	// this session during a long pause. Between updates only poll for work.
	beat := time.Since(s.lastBeat) >= heartbeat
	s.mu.Lock()
	var changes []Record
	for _, c := range s.calls {
		if beat || c.published != c.record.Status {
			changes = append(changes, c.record)
		}
	}
	s.mu.Unlock()

	requests, err := syncRecords(s.id, changes, beat, closing)
	if err != nil {
		return err
	}
	if beat {
		s.lastBeat = time.Now()
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range changes {
		if r.Ended.IsZero() {
			s.calls[r.ID].published = r.Status
		} else {
			delete(s.calls, r.ID)
		}
	}
	for _, id := range requests {
		if c := s.calls[id]; c != nil && c.cancel != nil {
			c.cancel()
			c.cancel = nil
		}
	}
	return nil
}
