package db

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"strings"
	"unicode/utf8"
)

var clickHouseNumeric = regexp.MustCompile(`^(?:U?Int(?:8|16|32|64|128|256)|B?Float(?:16|32|64)|Decimal(?:32|64|128|256)?\()`)

func clickHouseBaseType(typ string) string {
	for _, wrapper := range []string{"LowCardinality(", "Nullable("} {
		if strings.HasPrefix(typ, wrapper) && strings.HasSuffix(typ, ")") {
			typ = typ[len(wrapper) : len(typ)-1]
		}
	}
	return typ
}

// JSONCompactEachRowWithNamesAndTypes starts with two positional headers,
// even for an empty SELECT. Keep numeric tokens out of float64 and nested
// values in their original JSON representation. A late HTTP exception is
// text, not another row, and must fail even in the lookahead position.
func scanClickHouse(ctx context.Context, body io.Reader, out readOptions) (*QueryResult, error) {
	lines := bufio.NewScanner(body)
	lines.Buffer(nil, 16<<20)
	invalid := func() error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("invalid or incomplete ClickHouse result, check server limits and the 16 MiB row limit")
	}
	var names, types []string
	for _, dst := range []*[]string{&names, &types} {
		if !lines.Scan() || !utf8.Valid(lines.Bytes()) || json.Unmarshal(lines.Bytes(), dst) != nil {
			return nil, invalid()
		}
	}
	if len(names) == 0 || len(names) != len(types) {
		return nil, invalid()
	}
	r := &QueryResult{Columns: names, Numeric: make([]bool, len(names))}
	for i, typ := range types {
		if typ == "" {
			return nil, invalid()
		}
		r.Numeric[i] = clickHouseNumeric.MatchString(clickHouseBaseType(typ))
	}
	var cells []json.RawMessage
	var invalidRow bool
	next := func() bool {
		if !lines.Scan() {
			return false
		}
		if !utf8.Valid(lines.Bytes()) || json.Unmarshal(lines.Bytes(), &cells) != nil || len(cells) != len(names) {
			invalidRow = true
			return false
		}
		return true
	}
	r, err := out.scan(ctx, next, r, func(r *QueryResult) error {
		row := make([]string, len(cells))
		nulls := make([]bool, len(cells))
		for i, cell := range cells {
			switch cell[0] {
			case 'n':
				nulls[i] = true
			case '"':
				if json.Unmarshal(cell, &row[i]) != nil {
					return invalid()
				}
			default:
				row[i] = string(cell)
			}
		}
		r.Rows, r.Nulls = append(r.Rows, row), append(r.Nulls, nulls)
		return nil
	})
	if err != nil {
		return nil, err
	}
	if invalidRow || lines.Err() != nil || ctx.Err() != nil {
		return nil, invalid()
	}
	return r, nil
}
