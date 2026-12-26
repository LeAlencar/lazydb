package db

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// PageCursor retains only the primary key of a boundary row. The zero value
// uses page offsets, including for views and unsupported key types.
type PageCursor struct {
	keys     []cursorKey
	backward bool
}

type cursorKey struct {
	name, dataType, value string
	desc                  bool
}

type orderColumn struct {
	info ColumnInfo
	desc bool
}

// The two paging strategies must agree on the complete order, including
// the ascending primary-key tiebreakers of an explicitly descending sort.
func (v TableQuery) ordering(cols []ColumnInfo) ([]orderColumn, error) {
	var order []orderColumn
	if v.Active() {
		known := make(map[string]ColumnInfo, len(cols))
		for _, c := range cols {
			known[c.Name] = c
		}
		for _, f := range v.Filters {
			if _, ok := known[f.Column]; !ok {
				return nil, errors.New("filter column is unavailable")
			}
		}
		if v.Sort != "" {
			c, ok := known[v.Sort]
			if !ok {
				return nil, errors.New("sort column is unavailable")
			}
			order = append(order, orderColumn{c, v.Desc})
		}
	}
	for _, c := range cols {
		if c.IsPrimary && c.Name != v.Sort {
			order = append(order, orderColumn{c, false})
		}
	}
	return order, nil
}

// Avoid re-binding a formatted binary, floating-point, time or nullable key.
// Losing even one component could skip entire groups of records.
func seekableValue(c ColumnInfo, value string) bool {
	if !c.IsPrimary || c.IsNullable {
		return false
	}
	typ, _, _ := strings.Cut(strings.ToUpper(c.DataType), "(")
	typ = strings.TrimSuffix(typ, " UNSIGNED")
	switch typ {
	case "SMALLINT", "INTEGER", "INT", "INT2", "INT4", "INT8", "TINYINT", "MEDIUMINT", "BIGINT", "NUMBER":
		_, err := strconv.ParseInt(value, 10, 64)
		if err != nil {
			_, err = strconv.ParseUint(value, 10, 64)
		}
		return err == nil
	case "VARCHAR", "NVARCHAR", "VARCHAR2", "NVARCHAR2", "CHARACTER VARYING", "TEXT", "UUID", "UNIQUEIDENTIFIER":
		return true
	}
	return false
}

// Cursor anchors the next page after the last row, or the previous page
// before the first row. Key values come from the result, never the rendering.
func (v TableQuery) Cursor(cols []ColumnInfo, data *QueryResult, backward bool) PageCursor {
	if data == nil || len(data.Rows) == 0 {
		return PageCursor{}
	}
	order, err := v.ordering(cols)
	if err != nil || len(order) == 0 {
		return PageCursor{}
	}
	r := len(data.Rows) - 1
	if backward {
		r = 0
	}
	keys := make([]cursorKey, len(order))
	for i, c := range order {
		col := slices.Index(data.Columns, c.info.Name)
		if col < 0 || col >= len(data.Rows[r]) || data.IsNull(r, col) || data.IsBinary(r, col) || !seekableValue(c.info, data.Rows[r][col]) {
			return PageCursor{}
		}
		keys[i] = cursorKey{c.info.Name, c.info.DataType, data.Rows[r][col], c.desc}
	}
	return PageCursor{keys, backward}
}

func (c PageCursor) matches(order []orderColumn) bool {
	if len(c.keys) == 0 || len(order) != len(c.keys) {
		return false
	}
	for i, k := range c.keys {
		col := order[i]
		if k.name != col.info.Name || k.dataType != col.info.DataType || k.desc != col.desc || !col.info.IsPrimary || col.info.IsNullable {
			return false
		}
	}
	return true
}

func (d browser) bind(n int) string {
	if d.marker == "?" {
		return "?"
	}
	return fmt.Sprintf(d.marker, n)
}

// seek builds a lexicographic predicate. PostgreSQL and SQLite can use a
// composite index directly for a tuple range when all directions agree.
func (d browser) seek(cursor PageCursor, args []any) (string, []any) {
	bind := func(k cursorKey) string {
		args = append(args, k.value)
		p := d.bind(len(args))
		// MySQL can otherwise coerce an integer compared with a string to
		// double and lose precision beyond 2^53.
		if d.driver == "mysql" || d.driver == "mariadb" {
			if strings.HasPrefix(strings.ToUpper(k.dataType), "BIGINT") {
				return "CAST(" + p + " AS DECIMAL(20,0))"
			}
		}
		return p
	}
	keys := cursor.keys
	if len(keys) > 1 && !keys[0].desc && (d.driver == "postgres" || d.driver == "sqlite") {
		columns, params := make([]string, len(keys)), make([]string, len(keys))
		for i, k := range keys {
			columns[i], params[i] = d.quote(k.name), bind(k)
		}
		op := " > "
		if cursor.backward {
			op = " < "
		}
		return "(" + strings.Join(columns, ", ") + ")" + op + "(" + strings.Join(params, ", ") + ")", args
	}
	var s strings.Builder
	for i, k := range keys {
		name := d.quote(k.name)
		op := " > "
		if k.desc != cursor.backward {
			op = " < "
		}
		s.WriteString(name + op + bind(k))
		if i < len(keys)-1 {
			s.WriteString(" OR (" + name + " = " + bind(k) + " AND (")
		}
	}
	s.WriteString(strings.Repeat("))", len(keys)-1))
	return s.String(), args
}
