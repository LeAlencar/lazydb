package contract

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
)

// A rule needs an unambiguous interpretation even for an empty result.
// Unconstrained columns keep the full version 1 type union.
func (col *column) useOperand() string {
	for _, typ := range col.types {
		if typ == "number" || typ == "integer" {
			continue
		}
		if typ == "binary" || len(col.types) != 1 {
			return ""
		}
		return typ
	}
	col.numeric = true
	return "number"
}

func (col *column) loadRules(allowed, lower, upper json.RawMessage) error {
	if lower == nil && upper == nil && allowed == nil {
		return nil
	}
	kind := col.useOperand()
	if kind == "" {
		return errors.New("value rules require a single non-binary type or numeric types")
	}
	if lower != nil || upper != nil {
		if kind != "number" {
			return errors.New("min and max require numeric types")
		}
		col.min, col.max = bound(lower), bound(upper)
		if lower != nil && col.min == nil || upper != nil && col.max == nil ||
			col.min != nil && col.max != nil && col.min.compare(col.max) > 0 {
			return errors.New("expected decimal bounds with min <= max")
		}
	}
	if allowed != nil {
		invalid := errors.New("allowed requires a nonempty array of distinct strings matching the column type")
		var items []*string
		if json.Unmarshal(allowed, &items) != nil || len(items) == 0 {
			return invalid
		}
		col.allowed = make(map[string]bool, len(items))
		for _, item := range items {
			if item == nil || !col.accepts(*item, false) {
				return invalid
			}
			value := *item
			if col.numeric {
				value = parseDecimal(value).key()
			}
			if col.allowed[value] {
				return invalid
			}
			col.allowed[value] = true
		}
	}
	return nil
}

// Read a JSON number or quoted decimal without converting through float64.
func bound(raw json.RawMessage) *decimal {
	if raw == nil {
		return nil
	}
	s := string(raw)
	if raw[0] == '"' && json.Unmarshal(raw, &s) != nil {
		return nil
	}
	if !number.MatchString(s) {
		return nil
	}
	return parseDecimal(s)
}

func (c *Contract) useOperand(ordinal int) string {
	if ordinal < 1 || ordinal > len(c.columns) {
		return ""
	}
	return c.columns[ordinal-1].useOperand()
}

func (c *Contract) loadRelationships(comparisons []json.RawMessage) error {
	if comparisons != nil && len(comparisons) == 0 || c.unique != nil && len(c.unique) == 0 {
		return errors.New("contract comparisons and unique must be nonempty when supplied")
	}
	seen := make(map[comparison]bool)
	for i, raw := range comparisons {
		var test comparison
		fields := map[string]any{"left": &test.left, "right": &test.right, "op": &test.op}
		if !object(raw, fields) || len(fields) != 0 || !slices.Contains(operators, test.op) {
			return fmt.Errorf("contract comparison %d requires left, right and op (=, !=, <, <=, >, >=)", i+1)
		}
		kind := c.useOperand(test.left)
		if kind == "" || kind != c.useOperand(test.right) || test.left == test.right || seen[test] {
			return fmt.Errorf("contract comparison %d requires a distinct rule on two compatible non-binary column ordinals", i+1)
		}
		seen[test] = true
		test.left--
		test.right--
		c.comparisons = append(c.comparisons, test)
	}
	keys := make(map[string]bool)
	for i, key := range c.unique {
		for j, ordinal := range key {
			if c.useOperand(ordinal) == "" {
				return fmt.Errorf("contract unique key %d requires valid non-binary column ordinals with unambiguous types", i+1)
			}
			key[j]--
		}
		// Reordering the same columns cannot add a uniqueness constraint.
		sorted := slices.Clone(key)
		slices.Sort(sorted)
		id := fmt.Sprint(sorted)
		if len(key) == 0 || len(slices.Compact(sorted)) != len(key) || keys[id] {
			return fmt.Errorf("contract unique key %d requires a new combination of distinct column ordinals", i+1)
		}
		keys[id] = true
	}
	return nil
}
