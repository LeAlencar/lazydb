package rowdata

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"slices"

	"github.com/lealencar/lazydb/internal/db"
)

// Row follows the query JSON contract. A nil cell is SQL NULL.
type Row []*string

type Change struct {
	Before  Row   `json:"before"`
	After   Row   `json:"after"`
	Columns []int `json:"changed_columns"` // zero-based indexes into Diff.Columns
}

type Diff struct {
	Columns         []string `json:"columns"`
	Key             []string `json:"key"`
	Changed         []Change `json:"changed"`
	Removed         []Row    `json:"removed"`
	Inserted        []Row    `json:"inserted"`
	UnmatchedBefore []Row    `json:"unmatched_before"`
	UnmatchedAfter  []Row    `json:"unmatched_after"`
	UnchangedCount  int      `json:"unchanged_count"`
	RowCount        int      `json:"row_count"`
	TotalRows       int      `json:"total_rows"`
	BeforeTruncated bool     `json:"before_truncated"`
	AfterTruncated  bool     `json:"after_truncated"`
	OutputTruncated bool     `json:"output_truncated"`
	Truncated       bool     `json:"truncated"`
}

// Compare aligns two validated Read results by exact column name and key.
// The returned rows reference the inputs. Always index both complete snapshots
// before limiting the output, so a late duplicate cannot invalidate a match.
func Compare(ctx context.Context, before, after *db.QueryResult, keys []string, limit int) (*Diff, error) {
	if len(keys) == 0 {
		return nil, errors.New("diff requires --key COLUMN")
	}
	var keyCols []int
	for i, name := range keys {
		if name == "" || slices.Contains(keys[:i], name) {
			return nil, errors.New("supply distinct, nonempty --key columns")
		}
		col := slices.Index(before.Columns, name)
		if col < 0 {
			return nil, fmt.Errorf("before: key column %d not found", i+1)
		}
		keyCols = append(keyCols, col)
	}
	left, err := indexRows(ctx, before, before.Columns, keyCols, "before")
	if err != nil {
		return nil, err
	}
	right, err := indexRows(ctx, after, before.Columns, keyCols, "after")
	if err != nil {
		return nil, err
	}
	d := &Diff{
		Columns: before.Columns, Key: keys,
		Changed: []Change{}, Removed: []Row{}, Inserted: []Row{},
		UnmatchedBefore: []Row{}, UnmatchedAfter: []Row{},
		BeforeTruncated: before.Truncated, AfterTruncated: after.Truncated,
	}
	for i, row := range left.rows {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		j, ok := right.index[left.keys[i]]
		if !ok {
			// Absence on a partial side is not evidence of deletion.
			if after.Truncated {
				d.UnmatchedBefore = append(d.UnmatchedBefore, row)
			} else {
				d.Removed = append(d.Removed, row)
			}
			continue
		}
		next := right.rows[j]
		var changed []int
		for c, a := range row {
			b := next[c]
			if !equalCell(a, b) {
				changed = append(changed, c)
			}
		}
		if len(changed) == 0 {
			d.UnchangedCount++
		} else {
			d.Changed = append(d.Changed, Change{Before: row, After: next, Columns: changed})
		}
	}
	for j, row := range right.rows {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if _, ok := left.index[right.keys[j]]; !ok {
			if before.Truncated {
				d.UnmatchedAfter = append(d.UnmatchedAfter, row)
			} else {
				d.Inserted = append(d.Inserted, row)
			}
		}
	}
	d.TotalRows = len(d.Changed) + len(d.Removed) + len(d.Inserted) + len(d.UnmatchedBefore) + len(d.UnmatchedAfter)
	d.RowCount = d.TotalRows
	if limit > 0 && limit < d.TotalRows {
		d.RowCount = limit
		d.OutputTruncated = true
		d.Changed = d.Changed[:min(limit, len(d.Changed))]
		limit -= len(d.Changed)
		for _, group := range []*[]Row{&d.Removed, &d.Inserted, &d.UnmatchedBefore, &d.UnmatchedAfter} {
			*group = (*group)[:min(limit, len(*group))]
			limit -= len(*group)
		}
	}
	d.Truncated = d.BeforeTruncated || d.AfterTruncated || d.OutputTruncated
	return d, nil
}

func equalCell(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

type snapshot struct {
	rows  []Row
	keys  []string
	index map[string]int
}

func indexRows(ctx context.Context, data *db.QueryResult, columns []string, keyCols []int, side string) (*snapshot, error) {
	pos := make(map[string]int, len(data.Columns))
	for i, label := range data.Columns {
		if j, ok := pos[label]; ok {
			return nil, fmt.Errorf("%s: duplicate column labels at positions %d and %d", side, j+1, i+1)
		}
		pos[label] = i
	}
	order := make([]int, len(columns))
	for c, label := range columns {
		i, ok := pos[label]
		if !ok {
			return nil, fmt.Errorf("%s: missing column at before position %d", side, c+1)
		}
		order[c] = i
	}
	if len(pos) != len(order) {
		return nil, errors.New("after: extra columns, supply the same columns in both inputs")
	}

	n := len(data.Rows)
	s := &snapshot{rows: make([]Row, n), keys: make([]string, n), index: make(map[string]int, n)}
	var buf []byte
	for i, src := range data.Rows {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		row := make(Row, len(order))
		for c, j := range order {
			if !data.IsNull(i, j) {
				row[c] = &src[j]
			}
		}
		// Length-prefix arbitrary text, including embedded separators. Reserve
		// zero for NULL so an empty string has a different key.
		buf = buf[:0]
		for _, c := range keyCols {
			if row[c] == nil {
				buf = append(buf, 0)
			} else {
				buf = binary.AppendUvarint(buf, uint64(len(*row[c]))+1)
				buf = append(buf, *row[c]...)
			}
		}
		key := string(buf)
		if j, ok := s.index[key]; ok {
			return nil, fmt.Errorf("%s: duplicate key at rows %d and %d", side, j+1, i+1)
		}
		s.index[key] = i
		s.rows[i], s.keys[i] = row, key
	}
	return s, nil
}
