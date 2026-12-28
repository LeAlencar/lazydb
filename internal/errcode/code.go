// Package errcode classifies failures for the CLI and MCP. Codes and actions
// are a closed vocabulary. Never derive either from an error message.
package errcode

import (
	"context"
	"database/sql/driver"
	"errors"
	"io/fs"
	"maps"
	"net"
	"slices"
)

type Code string

const (
	InvalidInput     Code = "invalid_input"
	InvalidProfile   Code = "invalid_profile"
	Timeout          Code = "timeout"
	Cancelled        Code = "cancelled"
	PermissionDenied Code = "permission_denied"
	ExportConflict   Code = "export_conflict"
	ExportIncomplete Code = "export_incomplete"
	ExportUnverified Code = "export_unverified"
	ConnectionFailed Code = "connection_failed"
	Busy             Code = "busy"
	Failed           Code = "operation_failed"
)

var actions = map[Code]string{
	InvalidInput:     "correct_input",
	InvalidProfile:   "check_profile",
	Timeout:          "review_timeout",
	Cancelled:        "stop",
	PermissionDenied: "check_permissions",
	ExportConflict:   "choose_new_file",
	ExportIncomplete: "review_completeness",
	ExportUnverified: "review_completeness",
	ConnectionFailed: "reconnect",
	Busy:             "retry",
	Failed:           "stop",
}

func Codes() []Code { return slices.Sorted(maps.Keys(actions)) }

// Fields returns a fresh object so the CLI can add its legacy diagnostic
// fields. Only known contention failures suggest retrying the operation.
func (c Code) Fields() map[string]any {
	if _, ok := actions[c]; !ok {
		c = Failed
	}
	fields := map[string]any{"code": c, "action": actions[c]}
	if c == Busy {
		fields["retryable"] = true
	}
	return fields
}

type classified struct {
	error
	code Code
}

func (e classified) Unwrap() error { return e.error }

// Wrap retains the original message and cause, including PostgreSQL details.
func (c Code) Wrap(err error) error { return classified{err, c} }

func (c Code) New(message string) error { return c.Wrap(errors.New(message)) }

// Redact carries only the classification across a boundary where even a
// wrapped driver error might disclose credentials, SQL or bound values.
func Redact(err error, message string) error {
	return Classify(err, Failed).New(message)
}

// Classify uses fallback when only the caller knows which operation failed.
func Classify(err error, fallback Code) Code {
	code, _ := classify(err, fallback)
	return code
}

func classify(err error, fallback Code) (Code, string) {
	if e, ok := errors.AsType[classified](err); ok {
		if e.code == InvalidInput || e.code == Failed {
			_, category := driverFailure(e.error, e.code)
			return e.code, category
		}
		return e.code, ""
	}
	switch {
	case errors.Is(err, context.Canceled):
		return Cancelled, ""
	case errors.Is(err, context.DeadlineExceeded):
		return Timeout, ""
	case errors.Is(err, fs.ErrPermission):
		return PermissionDenied, ""
	case errors.Is(err, driver.ErrBadConn):
		return ConnectionFailed, ""
	}
	if e, ok := errors.AsType[net.Error](err); ok && e.Timeout() {
		return Timeout, ""
	}
	if d, ok := errors.AsType[Diagnostic](err); ok {
		return d.Code, d.Category
	}
	return driverFailure(err, fallback)
}
