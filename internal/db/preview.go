package db

import "strings"

// Preview returns the logical result set in display order. Page boundaries,
// reverse scans and the browser's one extra row are execution details.
func (v TableQuery) Preview(b Backend, schema, table string, cols []ColumnInfo) (string, []any, error) {
	d, err := browserFor(b)
	if err != nil {
		return "", nil, err
	}
	view, err := d.selectRows(schema, table, cols, v, PageCursor{})
	if err != nil {
		return "", nil, err
	}
	return view.statement(view.order), view.args, nil
}

type tableSelect struct {
	from          string
	args          []any
	order         []string
	seek, reverse bool
}

func (s tableSelect) statement(order []string) string {
	sql := "SELECT *" + s.from
	if len(order) > 0 {
		sql += "\nORDER BY " + strings.Join(order, ", ")
	}
	return sql
}

func (d browser) selectRows(schema, table string, cols []ColumnInfo, v TableQuery, cursor PageCursor) (tableSelect, error) {
	order, err := v.ordering(cols)
	if err != nil {
		return tableSelect{}, err
	}
	from, args, err := d.from(schema, table, v.Filters)
	if err != nil {
		return tableSelect{}, err
	}
	s := tableSelect{from: from, args: args, seek: cursor.matches(order)}
	if s.seek {
		condition, params := d.seek(cursor, args)
		if len(v.Filters) == 0 {
			s.from += "\nWHERE "
		} else {
			s.from += "\n  AND "
		}
		s.from += "(" + condition + ")"
		s.args, s.reverse = params, cursor.backward
	}
	for _, c := range order {
		term := d.quote(c.info.Name)
		if c.desc != s.reverse {
			term += " DESC"
		}
		s.order = append(s.order, term)
	}
	return s, nil
}
