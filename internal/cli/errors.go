package cli

import (
	"context"

	"github.com/lealencar/lazydb/internal/errcode"
)

// A read-only database connection can still produce files. Never suggest
// repeating a command just because it ran on a read-only connection.
func (o options) recoveryOperation(cmd string) errcode.Operation {
	if o.dryRun {
		return errcode.Other
	}
	if o.writesFiles() || o.snapshotPath != "" {
		return errcode.Export
	}
	switch cmd {
	case "ping", "databases", "schemas", "tables", "describe", "search", "context", "join", "query", "explain":
		return errcode.Read
	}
	return errcode.Other
}

func (p printer) exportError(code int, err error) int {
	return reportFor(p.err, p.machine, code, err, errcode.Export)
}

// A driver can report an interrupted socket or statement when our context
// expired. Prefer the known reason while preserving the driver's diagnostics.
func databaseError(ctx context.Context, err error, fallback errcode.Code) error {
	if d, ok := err.(errcode.Diagnostic); ok {
		if ctx.Err() != nil {
			return errcode.Diagnose(ctx.Err(), "")
		}
		return d
	}
	cause := err
	if ctx.Err() != nil {
		cause = ctx.Err()
	}
	return errcode.Classify(cause, fallback).Wrap(err)
}

func profileError(err error) error {
	return errcode.Classify(err, errcode.InvalidProfile).Wrap(err)
}
