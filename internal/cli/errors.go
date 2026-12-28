package cli

import (
	"context"

	"github.com/lealencar/lazydb/internal/errcode"
)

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
