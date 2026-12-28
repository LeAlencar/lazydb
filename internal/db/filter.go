package db

import (
	"errors"
	"strings"
)

// FilterOp's zero value preserves equality for selected cells and foreign keys.
type FilterOp string

const (
	OpEqual    FilterOp = ""
	OpNotEqual FilterOp = "<>"
	OpGreater  FilterOp = ">"
	OpAtLeast  FilterOp = ">="
	OpLess     FilterOp = "<"
	OpAtMost   FilterOp = "<="
	OpContains FilterOp = "contains"
	OpBetween  FilterOp = "BETWEEN"
	OpIn       FilterOp = "IN"
	OpNotNull  FilterOp = "IS NOT NULL"
)

// Filters are ANDed before pagination. Value is the raw scalar operand.
// BETWEEN and IN use Values instead. Null distinguishes SQL NULL from "NULL".
type Filter struct {
	Column, Value string
	Null          bool
	Op            FilterOp
	Values        []string
	// Only explicit input may be saved. Cell matches and relationship
	// navigation carry row data and must stay in memory.
	UserInput bool `json:"-"`
}

func (f Filter) Operator() string {
	switch {
	case f.Null:
		return "IS NULL"
	case f.Op == OpEqual:
		return "="
	default:
		return string(f.Op)
	}
}

var escapeLike = strings.NewReplacer("!", "!!", "%", "!%", "_", "!_")

// Use an explicit escape character across dialects, including when MySQL
// backslash escaping is disabled. SQL Server also accepts bracket patterns.
func (d browser) containsPattern(s string) string {
	pattern := escapeLike.Replace(s)
	if d.driver == "sqlserver" {
		pattern = strings.ReplaceAll(pattern, "[", "![")
	}
	return "%" + pattern + "%"
}

func (d browser) from(schema, table string, filters []Filter) (string, []any, error) {
	from := "\nFROM " + d.quote(schema) + "." + d.quote(table)
	var terms []string
	var args []any
	bind := func(value string) string {
		args = append(args, value)
		return d.bind(len(args))
	}
	for _, f := range filters {
		name := d.quote(f.Column)
		if f.Null {
			terms = append(terms, name+" IS NULL")
			continue
		}
		switch f.Op {
		case OpNotNull:
			terms = append(terms, name+" IS NOT NULL")
		case OpEqual, OpNotEqual, OpLess, OpAtMost, OpGreater, OpAtLeast:
			terms = append(terms, name+" "+f.Operator()+" "+bind(f.Value))
		case OpContains:
			if d.driver == "clickhouse" {
				terms = append(terms, "position("+name+", "+bind(f.Value)+") > 0")
				continue
			}
			terms = append(terms, name+" LIKE "+bind(d.containsPattern(f.Value))+" ESCAPE '!'")
		case OpBetween:
			if len(f.Values) != 2 {
				return "", nil, errors.New("BETWEEN requires two values")
			}
			terms = append(terms, name+" BETWEEN "+bind(f.Values[0])+" AND "+bind(f.Values[1]))
		case OpIn:
			if len(f.Values) == 0 {
				return "", nil, errors.New("IN requires at least one value")
			}
			markers := make([]string, len(f.Values))
			for i, value := range f.Values {
				markers[i] = bind(value)
			}
			terms = append(terms, name+" IN ("+strings.Join(markers, ", ")+")")
		default:
			return "", nil, errors.New("unknown filter operator")
		}
	}
	if len(terms) > 0 {
		from += "\nWHERE " + strings.Join(terms, "\n  AND ")
	}
	return from, args, nil
}
