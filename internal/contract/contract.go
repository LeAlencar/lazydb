// Package contract checks the ordered, masked result delivered by an export.
package contract

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/lealencar/lazydb/internal/db"
)

// Contract is immutable. A nil contract leaves existing exports unchanged.
type Contract struct {
	columns          []column
	minRows, maxRows int
}

type column struct {
	label    string
	types    []string
	nullable bool
}

// Violation contains only a fixed rule and one-based positions. Ordinal
// identifies a column, or the first missing/excess row for a count rule.
type Violation struct {
	Rule    string `json:"rule"`
	Ordinal int    `json:"ordinal"`
	Row     int    `json:"row,omitempty"`
}

func (v *Violation) Error() string {
	if v.Row != 0 {
		return fmt.Sprintf("result contract failed %s at row %d, column %d", v.Rule, v.Row, v.Ordinal)
	}
	if v.Rule == "min_rows" || v.Rule == "max_rows" {
		return fmt.Sprintf("result contract failed %s at row %d", v.Rule, v.Ordinal)
	}
	return fmt.Sprintf("result contract failed %s at column %d", v.Rule, v.Ordinal)
}

// CheckBatch checks even a header-only batch. The writer owns the running
// row count, so the same contract can be reused without retaining any rows.
func (c *Contract) CheckBatch(ctx context.Context, data *db.QueryResult, offset int) error {
	if c == nil {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(data.Columns) != len(c.columns) {
		return &Violation{Rule: "column_count", Ordinal: min(len(data.Columns), len(c.columns)) + 1}
	}
	for i, col := range c.columns {
		if col.label != data.Columns[i] {
			return &Violation{Rule: "label", Ordinal: i + 1}
		}
	}
	for i, row := range data.Rows {
		if err := ctx.Err(); err != nil {
			return err
		}
		n := offset + i + 1
		if n > c.maxRows {
			return &Violation{Rule: "max_rows", Ordinal: n}
		}
		if len(row) != len(c.columns) {
			return &Violation{Rule: "column_count", Ordinal: min(len(row), len(c.columns)) + 1, Row: n}
		}
		for j, value := range row {
			if data.IsNull(i, j) {
				if !c.columns[j].nullable {
					return &Violation{Rule: "nullable", Ordinal: j + 1, Row: n}
				}
			} else if !c.columns[j].accepts(value, data.IsBinary(i, j)) {
				return &Violation{Rule: "type", Ordinal: j + 1, Row: n}
			}
		}
	}
	return nil
}

// Finish checks the lower bound once, after the last batch or local cap.
func (c *Contract) Finish(rows int) error {
	if c != nil && rows < c.minRows {
		return &Violation{Rule: "min_rows", Ordinal: rows + 1}
	}
	return nil
}

// Check validates a bounded result before displaying anything.
func (c *Contract) Check(ctx context.Context, data *db.QueryResult) error {
	if err := c.CheckBatch(ctx, data, 0); err != nil {
		return err
	}
	return c.Finish(len(data.Rows))
}

// Check the spelling supplied by the driver or offline reader. Numeric
// conversion could lose precision or reject a perfectly valid long decimal.
var (
	integer = regexp.MustCompile(`^[+-]?[0-9]+$`)
	number  = regexp.MustCompile(`^[+-]?[0-9]+(\.[0-9]+)?([eE][+-]?[0-9]+)?$`)
)

func (col column) accepts(value string, binary bool) bool {
	if binary {
		return slices.Contains(col.types, "binary")
	}
	for _, typ := range col.types {
		switch typ {
		case "text":
			return utf8.ValidString(value)
		case "integer":
			if integer.MatchString(value) {
				return true
			}
		case "number":
			if number.MatchString(value) {
				return true
			}
		case "boolean":
			if value == "true" || value == "false" {
				return true
			}
		case "date":
			if len(value) == len(time.DateOnly) {
				if _, err := time.Parse(time.DateOnly, value); err == nil {
					return true
				}
			}
		}
	}
	return false
}
