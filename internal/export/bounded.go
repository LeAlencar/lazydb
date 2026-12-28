package export

import (
	"context"
	"errors"

	"github.com/lealencar/lazydb/internal/chart"
	"github.com/lealencar/lazydb/internal/db"
)

const (
	DisplayMaxRows       = chart.MaxRows
	DisplayMaxColumns    = 256
	DisplayMaxLabelBytes = 256
	DisplayMaxBytes      = 4 << 20
)

// ReadBounded retains a masked result for display. Check the budget as
// batches arrive so many wide rows cannot accumulate behind a row count cap.
func ReadBounded(ctx context.Context, b db.Backend, sql string, limit int, mask Mask, args ...any) (*db.QueryResult, error) {
	if limit < 1 || limit > DisplayMaxRows {
		return nil, errors.New("expected a display limit from 1 to 500")
	}
	size := 0
	r := &db.QueryResult{}
	truncated, err := db.StreamRead(ctx, b, sql, limit, func(batch *db.QueryResult) error {
		if err := validateBatch(batch, true, len(r.Rows)); err != nil {
			return err
		}
		if len(batch.Columns) > DisplayMaxColumns {
			return errors.New("display exceeds 256 columns")
		}
		if r.Columns == nil {
			r.Columns = batch.Columns
			for _, name := range batch.Columns {
				if len(name) > DisplayMaxLabelBytes {
					return errors.New("display column name exceeds 256 bytes")
				}
				size += len(name)
			}
		}
		masked, err := mask.Apply(batch)
		if err != nil {
			return err
		}
		for _, row := range masked.Rows {
			for _, v := range row {
				size += len(v)
			}
		}
		if size > DisplayMaxBytes {
			return errors.New("display exceeds 4 MiB")
		}
		r.AppendBatch(masked)
		return ctx.Err()
	}, args...)
	if err != nil {
		return nil, err
	}
	r.Truncated = truncated
	return r, nil
}
