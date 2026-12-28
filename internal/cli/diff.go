package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/errcode"
	"github.com/lealencar/lazydb/internal/export"
	"github.com/lealencar/lazydb/internal/rowdata"
)

func diffGuide() any {
	return map[string]any{
		"query": map[string]any{
			"usage":     "diff query --from NAME --to NAME --key COLUMN [-f PATH] [--mask LABELS] [--limit N] [--timeout DURATION] [--json | --format table]",
			"read_only": true, "offline": false, "read_timing": queryDiffTiming,
			"source":        "One reviewed query from --file or stdin. Use two distinct, exact saved connection names.",
			"limit":         "Cap rows per side. Include all differences within those reads. Check before_truncated and after_truncated for uncertain matches.",
			"default_limit": defaultLimit, "max_rows": export.DisplayMaxRows, "max_bytes": export.DisplayMaxBytes,
			"max_columns": export.DisplayMaxColumns, "max_label_bytes": export.DisplayMaxLabelBytes, "max_sql_bytes": snapshotSQLBytes,
			"mask": "Apply --mask to both sides after comparing. masked_columns lists zero-based indexes in from order.",
		},
		"schema": map[string]any{
			"usage":     "diff --from NAME --to NAME [--timeout DURATION] [--json | --format table]",
			"read_only": true,
			"scope":     "All visible tables and views in each saved connection's default schema, columns, indexes and declared constraints. No row samples or migrations.",
			"result":    "Check partial, from.issues, to.issues and different_dialects. Changes are from_only, to_only or changed with before, after and changed_fields. SQL expressions are withheld.",
		},
		"offline":             true,
		"source":              "BEFORE AFTER are file paths, use - for at most one stdin input",
		"input":               []string{"json", "jsonl", "csv"},
		"key":                 "Repeat --key COLUMN for a composite key. Each input must have unique keys and the same unique, case-sensitive column names.",
		"outputs":             []string{"table", "json", "--interactive"},
		"default_table_limit": defaultLimit,
		"limit":               "Limit combined output after comparing both inputs. JSON and interactive output default to all differences. Input limits match render per side.",
		"result": map[string]string{
			"columns":          "before column order for all rows, each cell is text or null",
			"key":              "ordered key column names",
			"changed":          "before and after row arrays with zero-based changed_columns indexes",
			"removed":          "rows found only in before when after is complete",
			"inserted":         "rows found only in after when before is complete",
			"unmatched_before": "before rows missing from a truncated after input",
			"unmatched_after":  "after rows missing from a truncated before input",
			"unchanged_count":  "equal rows omitted",
			"row_count":        "returned differences including unmatched rows",
			"total_rows":       "differences including unmatched rows before the output limit",
			"before_truncated": "before input marked incomplete",
			"after_truncated":  "after input marked incomplete",
			"output_truncated": "output limit omitted differences",
			"truncated":        "true if before_truncated, after_truncated or output_truncated",
		},
	}
}

func (p printer) diffRows(ctx context.Context, o options, before, after string, in io.Reader) int {
	fail := func(code int, err error) int { return report(p.err, p.machine, code, err) }
	var inputs [2]*db.QueryResult
	for i, path := range []string{before, after} {
		side := []string{"before", "after"}[i]
		var err error
		if path != "-" {
			f, openErr := os.Open(path)
			if openErr != nil {
				return fail(1, errcode.Redact(openErr, side+": cannot open diff input file"))
			}
			inputs[i], err = rowdata.Read(ctx, f, o.input)
			f.Close()
		} else {
			inputs[i], err = rowdata.Read(ctx, in, o.input)
		}
		if err != nil {
			if ctx.Err() != nil {
				return fail(1, ctx.Err())
			}
			return fail(2, fmt.Errorf("%s: %w", side, err))
		}
	}
	d, err := rowdata.Compare(ctx, inputs[0], inputs[1], o.keys, o.limit)
	if err != nil {
		if ctx.Err() != nil {
			return fail(1, ctx.Err())
		}
		return fail(2, err)
	}
	p.audit.Result(d.RowCount, d.Truncated)
	if p.machine {
		if err := json.NewEncoder(p.out).Encode(d); err != nil {
			return fail(1, err)
		}
		return 0
	}
	table, summary := diffTable(d), diffSummary(d)
	if o.interactive {
		return p.browseTerminal(ctx, in, "diff", newDiffView(table, summary))
	}
	if len(table.Rows) > 0 {
		if err := p.table(table); err != nil {
			return fail(1, err)
		}
	}
	if _, err := fmt.Fprintln(p.out, summary); err != nil {
		return fail(1, err)
	}
	return 0
}

func diffSummary(d *rowdata.Diff) string {
	var parts []string
	if d.BeforeTruncated {
		parts = append(parts, "before truncated")
	}
	if d.AfterTruncated {
		parts = append(parts, "after truncated")
	}
	if d.OutputTruncated {
		parts = append(parts, fmt.Sprintf("output truncated (%d of %d)", d.RowCount, d.TotalRows))
	}
	if n := len(d.UnmatchedBefore) + len(d.UnmatchedAfter); n > 0 {
		parts = append(parts, fmt.Sprintf("%d unmatched", n))
	}
	parts = append(parts, fmt.Sprintf("%d changed · %d removed · %d inserted · %d unchanged", len(d.Changed), len(d.Removed), len(d.Inserted), d.UnchangedCount))
	return strings.Join(parts, " · ")
}

// Keep keys first and show both values in each changed cell. Quoting text
// keeps empty strings, literal "NULL" and arrow characters unambiguous.
func diffTable(d *rowdata.Diff) *db.QueryResult {
	data := &db.QueryResult{Columns: []string{"Change"}}
	position := make([]int, len(d.Columns))
	for _, key := range d.Key {
		position[slices.Index(d.Columns, key)] = len(data.Columns)
		data.Columns = append(data.Columns, key+" (key)")
	}
	for c, label := range d.Columns {
		if position[c] == 0 {
			position[c] = len(data.Columns)
			data.Columns = append(data.Columns, label)
		}
	}
	value := func(v *string) string {
		if v == nil {
			return "NULL"
		}
		return strconv.Quote(*v)
	}
	add := func(kind string, row, after rowdata.Row, changed []int) {
		cells := make([]string, len(data.Columns))
		nulls := make([]bool, len(cells))
		cells[0] = kind
		for c, v := range row {
			cells[position[c]] = value(v)
			nulls[position[c]] = v == nil
		}
		for _, c := range changed {
			cells[position[c]] += " → " + value(after[c])
			nulls[position[c]] = false
		}
		data.Rows = append(data.Rows, cells)
		data.Nulls = append(data.Nulls, nulls)
	}
	for _, change := range d.Changed {
		add("changed", change.Before, change.After, change.Columns)
	}
	for _, row := range d.Removed {
		add("removed", row, nil, nil)
	}
	for _, row := range d.Inserted {
		add("inserted", row, nil, nil)
	}
	for _, row := range d.UnmatchedBefore {
		add("before only ?", row, nil, nil)
	}
	for _, row := range d.UnmatchedAfter {
		add("after only ?", row, nil, nil)
	}
	return data
}
