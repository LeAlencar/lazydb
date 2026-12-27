package cli

import (
	"context"
	"errors"
	"fmt"

	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/export"
)

const (
	defaultPreviewLimit = 20
	maxPreviewLimit     = 100
)

func (p printer) previewReport(ctx context.Context, pool db.Backend, template *boundReport, o options) int {
	fail := func(err error) int { return report(p.err, p.machine, 1, err) }
	// Wide rows can span several batches. Retain only masked data and wait for
	// the final lookahead and cursor checks before writing anything to stdout.
	var sample db.QueryResult
	var maskErr error
	truncated, err := db.StreamRead(ctx, pool, template.SQL(pool.Driver()), o.limit, func(batch *db.QueryResult) error {
		masked, err := o.mask.Apply(batch)
		if err != nil {
			maskErr = err
			return err
		}
		sample.Columns = masked.Columns
		sample.AppendBatch(masked)
		return nil
	}, template.args...)
	if ctx.Err() != nil {
		return fail(ctx.Err())
	}
	if maskErr != nil {
		return fail(maskErr)
	}
	if err != nil || len(sample.Columns) == 0 {
		// Driver diagnostics may include SQL, parameters or unmasked cells.
		return fail(errors.New("report preview failed, check the read-only SQL and result columns"))
	}
	sample.Truncated = truncated
	p.audit.Result(len(sample.Rows), truncated)
	if p.machine {
		err = export.WriteJSON(p.out, &sample)
	} else if err = p.table(&sample); err == nil {
		_, err = fmt.Fprintf(p.out, "\nPreview · %s\n", sample.Summary())
	}
	if err != nil {
		return fail(err)
	}
	return 0
}
