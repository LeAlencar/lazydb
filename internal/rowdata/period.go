package rowdata

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"slices"

	"github.com/lealencar/lazydb/internal/db"
)

// PeriodComparison deliberately retains no rows or key values.
type PeriodComparison struct {
	BeforeRowCount       int           `json:"before_row_count"`
	AfterRowCount        int           `json:"after_row_count"`
	BeforeTruncated      bool          `json:"before_truncated"`
	AfterTruncated       bool          `json:"after_truncated"`
	Truncated            bool          `json:"truncated"`
	AddedCount           int           `json:"added_count"`
	RemovedCount         int           `json:"removed_count"`
	ChangedCount         int           `json:"changed_count"`
	UnchangedCount       int           `json:"unchanged_count"`
	UnmatchedBeforeCount int           `json:"unmatched_before_count"`
	UnmatchedAfterCount  int           `json:"unmatched_after_count"`
	Totals               []PeriodTotal `json:"totals"`
}

type PeriodTotal struct {
	Column             string  `json:"column"`
	Before             *string `json:"before"`
	After              *string `json:"after"`
	BeforeNulls        int     `json:"before_nulls"`
	AfterNulls         int     `json:"after_nulls"`
	Difference         *string `json:"difference"`
	AbsoluteDifference *string `json:"absolute_difference"`
	PercentageChange   *string `json:"percentage_change"`
	UndefinedReason    string  `json:"undefined_reason,omitempty"`
}

// ComparePeriods accepts two bounded reads of the same report. Resolve
// selections against the common schema before any cell can affect a count
// or total. Even a NULL transition in a masked column must stay invisible.
func ComparePeriods(ctx context.Context, before, after *db.QueryResult, keys, values []string, hidden []bool) (*PeriodComparison, error) {
	if !slices.Equal(before.Columns, after.Columns) || len(hidden) != len(before.Columns) {
		return nil, errors.New("report columns changed between reads")
	}
	selected := slices.Concat(keys, values)
	indexes := make([]int, len(selected))
	for i, name := range selected {
		flag, pos := "--key", i+1
		if i >= len(keys) {
			flag, pos = "--value", i-len(keys)+1
		}
		c := slices.Index(before.Columns, name)
		if c < 0 || slices.Contains(before.Columns[c+1:], name) {
			return nil, fmt.Errorf("%s column %d must match exactly one output label", flag, pos)
		}
		if hidden[c] {
			return nil, fmt.Errorf("%s column %d is masked and cannot be compared", flag, pos)
		}
		indexes[i] = c
	}
	var inputs [2]*db.QueryResult
	for side, src := range []*db.QueryResult{before, after} {
		dst := &db.QueryResult{Columns: selected, Truncated: src.Truncated}
		for r, row := range src.Rows {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			cells, nulls := make([]string, len(selected)), make([]bool, len(selected))
			for i, c := range indexes {
				if i >= len(keys) && src.IsBinary(r, c) {
					return nil, fmt.Errorf("%s: binary cell in --value column %d at row %d", []string{"before", "after"}[side], i-len(keys)+1, r+1)
				}
				cells[i], nulls[i] = row[c], src.IsNull(r, c)
			}
			dst.Rows = append(dst.Rows, cells)
			dst.Nulls = append(dst.Nulls, nulls)
		}
		inputs[side] = dst
	}
	diff, err := Compare(ctx, inputs[0], inputs[1], keys, 0)
	if err != nil {
		return nil, err
	}
	result := &PeriodComparison{
		BeforeRowCount: len(before.Rows), AfterRowCount: len(after.Rows),
		BeforeTruncated: diff.BeforeTruncated, AfterTruncated: diff.AfterTruncated, Truncated: diff.Truncated,
		AddedCount: len(diff.Inserted), RemovedCount: len(diff.Removed),
		ChangedCount: len(diff.Changed), UnchangedCount: diff.UnchangedCount,
		UnmatchedBeforeCount: len(diff.UnmatchedBefore), UnmatchedAfterCount: len(diff.UnmatchedAfter),
		Totals: make([]PeriodTotal, len(values)),
	}
	for i, name := range values {
		total, err := periodTotal(ctx, inputs, len(keys), i)
		if err != nil {
			return nil, err
		}
		total.Column = name
		result.Totals[i] = total
	}
	return result, ctx.Err()
}

func periodTotal(ctx context.Context, inputs [2]*db.QueryResult, keyCount, index int) (PeriodTotal, error) {
	col := keyCount + index
	var total PeriodTotal
	var sums [2]big.Rat
	for side, src := range inputs {
		nulls := 0
		for r, row := range src.Rows {
			if err := ctx.Err(); err != nil {
				return total, err
			}
			if src.IsNull(r, col) {
				nulls++
				continue
			}
			n, ok := decimal(row[col])
			if !ok {
				return total, fmt.Errorf("%s: expected a decimal in --value column %d at row %d", []string{"before", "after"}[side], index+1, r+1)
			}
			sums[side].Add(&sums[side], n)
		}
		var sum *string
		if !src.Truncated && len(src.Rows) > 0 && nulls == 0 {
			sum = new(exactString(&sums[side]))
		}
		if side == 0 {
			total.Before, total.BeforeNulls = sum, nulls
		} else {
			total.After, total.AfterNulls = sum, nulls
		}
	}
	switch {
	case inputs[0].Truncated || inputs[1].Truncated:
		total.UndefinedReason = "truncated"
	case len(inputs[0].Rows) == 0 || len(inputs[1].Rows) == 0:
		total.UndefinedReason = "empty_period"
	case total.BeforeNulls+total.AfterNulls > 0:
		total.UndefinedReason = "null_values"
	default:
		delta := new(big.Rat).Sub(&sums[1], &sums[0])
		total.Difference = new(exactString(delta))
		total.AbsoluteDifference = new(exactString(new(big.Rat).Abs(delta)))
		if sums[0].Sign() == 0 {
			total.UndefinedReason = "zero_baseline"
		} else {
			percent := new(big.Rat).Mul(delta, big.NewRat(100, 1))
			total.PercentageChange = new(exactString(percent.Quo(percent, &sums[0])))
		}
	}
	return total, nil
}
