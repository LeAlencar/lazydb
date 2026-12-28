package export

import "github.com/lealencar/lazydb/internal/rowdata"

// RedactDiff masks the output of rowdata.Compare in place, after matching
// keys and identifying changes. Replace pointers, leaving source data intact.
func (m Mask) RedactDiff(d *rowdata.Diff) ([]int, error) {
	var meta Metadata
	if _, err := meta.resolveMask(m, d.Columns); err != nil {
		return nil, err
	}
	if len(meta.MaskedColumns) == 0 {
		return meta.MaskedColumns, nil
	}
	replacement := redacted
	hide := func(row rowdata.Row) {
		for _, i := range meta.MaskedColumns {
			if row[i] != nil {
				row[i] = &replacement
			}
		}
	}
	for _, change := range d.Changed {
		hide(change.Before)
		hide(change.After)
	}
	for _, group := range [][]rowdata.Row{d.Removed, d.Inserted, d.UnmatchedBefore, d.UnmatchedAfter} {
		for _, row := range group {
			hide(row)
		}
	}
	return meta.MaskedColumns, nil
}
