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
	comparisons      []comparison
	unique           [][]int
}

type column struct {
	label    string
	types    []string
	nullable bool
	numeric  bool // normalize only operands of numeric rules
	allowed  map[string]bool
	min, max *decimal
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
		msg := fmt.Sprintf("result contract failed %s at row %d, column %d", v.Rule, v.Row, v.Ordinal)
		switch v.Rule {
		case "unique_limit":
			return fmt.Sprintf("%s (maximum %d keys and %d encoded bytes per export)", msg, MaxUniqueKeys, MaxUniqueBytes)
		case "number_limit":
			return fmt.Sprintf("%s (maximum %d bytes per numeric operand)", msg, MaxNumberBytes)
		}
		return msg
	}
	if v.Rule == "min_rows" || v.Rule == "max_rows" {
		return fmt.Sprintf("result contract failed %s at row %d", v.Rule, v.Ordinal)
	}
	return fmt.Sprintf("result contract failed %s at column %d", v.Rule, v.Ordinal)
}

// Validator belongs to a single export. Only unique rules need to keep
// information about previous batches.
type Validator struct {
	contract *Contract
	rows     int
	keys     keyIndex
}

func (c *Contract) Validator() *Validator {
	if c == nil {
		return nil
	}
	return &Validator{contract: c, keys: newKeyIndex(len(c.unique))}
}

// CheckBatch checks even a header-only batch. Stop on the first error.
func (v *Validator) CheckBatch(ctx context.Context, data *db.QueryResult) error {
	if v == nil {
		return nil
	}
	c := v.contract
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
	var values []scalar
	if len(c.comparisons) != 0 || len(c.unique) != 0 {
		values = make([]scalar, len(c.columns))
	}
	for i, row := range data.Rows {
		n := v.rows + 1
		if n > c.maxRows {
			return &Violation{Rule: "max_rows", Ordinal: n}
		}
		if len(row) != len(c.columns) {
			return &Violation{Rule: "column_count", Ordinal: min(len(row), len(c.columns)) + 1, Row: n}
		}
		for j, value := range row {
			if err := ctx.Err(); err != nil {
				return err
			}
			cell, rule := c.columns[j].checkValue(value, data.IsNull(i, j), data.IsBinary(i, j))
			if rule != "" {
				return &Violation{Rule: rule, Ordinal: j + 1, Row: n}
			}
			if values != nil {
				values[j] = cell
			}
		}
		for _, test := range c.comparisons {
			if err := ctx.Err(); err != nil {
				return err
			}
			if !test.matches(values) {
				return &Violation{Rule: "comparison", Ordinal: test.left + 1, Row: n}
			}
		}
		for k, key := range c.unique {
			if err := ctx.Err(); err != nil {
				return err
			}
			if rule := v.keys.add(k, key, values); rule != "" {
				return &Violation{Rule: rule, Ordinal: key[0] + 1, Row: n}
			}
		}
		v.rows++
	}
	return ctx.Err()
}

// Finish checks the lower bound once, after the last batch or local cap.
func (v *Validator) Finish() error {
	if v != nil && v.rows < v.contract.minRows {
		return &Violation{Rule: "min_rows", Ordinal: v.rows + 1}
	}
	return nil
}

// Check validates a bounded result before displaying anything.
func (c *Contract) Check(ctx context.Context, data *db.QueryResult) error {
	v := c.Validator()
	if err := v.CheckBatch(ctx, data); err != nil {
		return err
	}
	return v.Finish()
}

// Check the spelling supplied by the driver or offline reader. Numeric
// conversion could lose precision or reject a perfectly valid long decimal.
var (
	integer = regexp.MustCompile(`^[+-]?[0-9]+$`)
	number  = regexp.MustCompile(`^[+-]?[0-9]+(\.[0-9]+)?([eE][+-]?[0-9]+)?$`)
)

func (col *column) accepts(value string, binary bool) bool {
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
