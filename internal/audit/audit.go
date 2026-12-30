// Package audit records bounded, opt-in operation metadata. Keep the wire
// format closed: no argument maps, SQL, errors, driver outputs or row values.
package audit

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sync"
	"time"
)

const Environment = "LAZYDB_AUDIT_DIR"

type record struct {
	Timestamp  time.Time `json:"timestamp"`
	Source     string    `json:"source"`
	Action     string    `json:"action"`
	Profile    string    `json:"profile"`
	DurationMS int64     `json:"duration_ms"`
	Status     string    `json:"status"`
	Count      int       `json:"count"`
	Truncated  bool      `json:"truncated"`
}

type log struct {
	dir    string
	stderr io.Writer
	warn   sync.Once
}

// Operation belongs to one command or tool call. A nil operation disables
// recording. Concurrent MCP calls share only the log and its warning budget.
type Operation struct {
	log   *log
	start time.Time
	event record
}

func StartCLI(stderr io.Writer, action string) *Operation {
	dir := os.Getenv(Environment)
	if dir == "" {
		return nil
	}
	switch action {
	case "analysis save", "analysis inspect", "analysis read", "analysis delete", "analysis prune", "open":
	case "receipts list", "receipts trend", "receipts paths", "receipts clear", "report verify", "mcp receipt":
	case "report bundle", "report deliver", "report package":
	case "schedule enable", "schedule list", "schedule pause", "schedule resume", "schedule remove", "schedule run", "schedule receipts":
	case "batch report", "batch check", "batch deliver", "grants create", "grants list", "grants revoke", "activity":
	case "config path", "config check", "clients", "clients add", "connections", "connections add", "connections import", "connections import-op", "connections op-list", "connections migrate", "connections remove",
		"diff", "diff query", "drivers", "completion", "databases", "search", "mcp", "report", "report list", "report presets", "report describe", "report run", "report incremental", "render", "sql",
		"stats", "stats query", "workbook", "dashboard", "explain", "doctor", "watch", "report preview", "report compare", "update":
	default:
		action = toolAction(action)
	}
	return &Operation{log: &log{dir: dir, stderr: stderr}, start: time.Now(), event: record{Source: "cli", Action: action, Profile: "none"}}
}

// Never copy an unrecognized client-supplied name, even on validation failure.
func toolAction(name string) string {
	switch name {
	case "list_connections", "ping", "schemas", "tables", "describe", "context", "join", "query", "list_reports", "describe_report", "run_report", "propose_export":
		return name
	}
	return "unknown"
}

// Target takes only the saved name and demo flag. Direct targets all share
// one label, regardless of how a connection string or path was supplied.
func (op *Operation) Target(name string, demo bool) {
	if op == nil {
		return
	}
	switch {
	case name != "":
		sum := sha256.Sum256([]byte(name))
		op.event.Profile = "profile:" + hex.EncodeToString(sum[:16])
	case demo:
		op.event.Profile = "demo"
	default:
		op.event.Profile = "direct"
	}
}

func (op *Operation) Tool(name string) *Operation {
	if op == nil {
		return nil
	}
	return &Operation{log: op.log, start: time.Now(), event: record{Source: "mcp", Action: toolAction(name), Profile: op.event.Profile}}
}

// Result accepts only the size and truncation of the returned collection.
func (op *Operation) Result(count int, truncated bool) {
	if op != nil {
		op.event.Count, op.event.Truncated = count, truncated
	}
}

// Finish records the outcome even if the request context has expired.
// Storage failures never change the result or write to protocol stdout.
func (op *Operation) Finish(ctxErr error, failed bool) {
	if op == nil {
		return
	}
	e := op.event
	now := time.Now()
	e.Timestamp, e.DurationMS = now.UTC(), now.Sub(op.start).Milliseconds()
	switch {
	case ctxErr == context.Canceled:
		e.Status = "cancelled"
	case ctxErr == context.DeadlineExceeded:
		e.Status = "timeout"
	case failed:
		e.Status = "error"
	default:
		e.Status = "ok"
	}
	if e.Status != "ok" {
		e.Count, e.Truncated = 0, false
	}
	line, err := json.Marshal(e)
	if err != nil || appendRecord(op.log.dir, append(line, '\n')) != nil {
		op.log.warn.Do(func() {
			fmt.Fprintln(op.log.stderr, `{"warning":"lazydb could not write the private audit log"}`)
		})
	}
}

type contextKey struct{}

// Context carries a session or request operation across MCP middleware.
func (op *Operation) Context(ctx context.Context) context.Context {
	if op == nil {
		return ctx
	}
	return context.WithValue(ctx, contextKey{}, op)
}

func FromContext(ctx context.Context) *Operation {
	op, _ := ctx.Value(contextKey{}).(*Operation)
	return op
}
