// Package reportbuilder turns a snapshot of one table's catalog into unbound
// template source. It has no access to a connection, page rows or filter values.
package reportbuilder

import (
	"errors"
	"fmt"
	"strings"

	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/reporttemplate"
)

const (
	projection = iota
	filters
	ordering
	preview
)

var (
	outputs    = [...]string{"-", "value", "COUNT", "SUM", "AVG", "MIN", "MAX"}
	operators  = [...]string{"", "=", ">=", "<=", "<>", ">", "<"}
	types      = [...]string{"text", "int", "bool", "date", "month"}
	directions = [...]string{"", "ASC", "DESC"}
)

type field struct {
	name, dataType, quoted        string
	output, operator, kind, order int
}

type Model struct {
	table                     string
	fields                    []field
	stage, prior, row, offset int
	problem                   string
	draft                     reporttemplate.Draft
}

func New(driver, schema, table string, columns []db.ColumnInfo) (*Model, error) {
	if table == "" || len(columns) == 0 {
		return nil, errors.New("open a table with columns first")
	}
	// The editor must preserve every catalog byte. ClickHouse backslash
	// escapes for embedded backticks aren't understood by template markers.
	supported := func(s string) bool {
		if render.Cell(s) != s || driver == "clickhouse" && strings.ContainsRune(s, '`') {
			return false
		}
		// A bracket escape can end a span for the portable marker
		// scanner. Never let a name contribute a value binding.
		if driver == "sqlserver" && strings.ContainsRune(s, ']') {
			t, err := reporttemplate.Parse("draft", db.QuoteIdentifier(driver, s))
			return err == nil && len(t.Parameters) == 0
		}
		return true
	}
	if !supported(schema) || !supported(table) {
		return nil, errors.New("cannot represent the table name in a template")
	}
	m := &Model{table: db.QuoteIdentifier(driver, table)}
	if schema != "" {
		m.table = db.QuoteIdentifier(driver, schema) + "." + m.table
	}
	seen := make(map[string]bool)
	for i, c := range columns {
		if c.Name == "" || !supported(c.Name) || seen[c.Name] {
			return nil, fmt.Errorf("column #%d has a duplicate or unsupported name", i+1)
		}
		seen[c.Name] = true
		f := field{name: c.Name, quoted: db.QuoteIdentifier(driver, c.Name), dataType: render.Cell(c.DataType)}
		base, _, _ := strings.Cut(strings.ToLower(c.DataType), "(")
		switch base {
		case "smallint", "integer", "bigint", "int", "int2", "int4", "int8", "tinyint", "mediumint":
			f.kind = 1
		case "bool", "boolean":
			f.kind = 2
		case "date":
			f.kind = 3
		}
		m.fields = append(m.fields, f)
	}
	return m, nil
}

func (f field) condition(i int) string {
	return fmt.Sprintf("%s {{p%d:%s}}", operators[f.operator], i+1, types[f.kind])
}

func (m *Model) source() (string, error) {
	var columns, where, groups, order []string
	aggregate := false
	for i, f := range m.fields {
		if f.operator != 0 {
			where = append(where, f.quoted+" "+f.condition(i))
		}
		if f.output == 0 {
			continue
		}
		expr := f.quoted
		if f.output == 1 {
			groups = append(groups, expr)
		} else {
			// Preserve output labels for profile masks, including aggregates.
			aggregate = true
			expr = outputs[f.output] + "(" + expr + ") AS " + expr
		}
		columns = append(columns, expr)
		if f.order != 0 {
			order = append(order, f.quoted+" "+directions[f.order])
		}
	}
	if len(columns) == 0 {
		return "", errors.New("select an output column")
	}
	sql := "SELECT " + strings.Join(columns, ",\n       ") + "\nFROM " + m.table
	if len(where) > 0 {
		sql += "\nWHERE " + strings.Join(where, "\n  AND ")
	}
	if aggregate && len(groups) > 0 {
		sql += "\nGROUP BY " + strings.Join(groups, ", ")
	}
	if len(order) > 0 {
		sql += "\nORDER BY " + strings.Join(order, ", ")
	}
	// Validate using a temporary name until the user names the draft.
	t, err := (reporttemplate.Draft{Name: "draft", SQL: sql}).Validate()
	if err != nil || len(t.Parameters) != len(where) {
		return "", errors.New("cannot represent this selection as a template")
	}
	return sql, nil
}

func (m *Model) Draft() reporttemplate.Draft { return m.draft }

// Back preserves the name. Never overwrite SQL that the user edited by hand.
func (m *Model) Back(draft reporttemplate.Draft) bool {
	if m.draft.SQL != draft.SQL {
		return false
	}
	m.draft.Name = draft.Name
	return true
}

// Key returns true only on explicit handoff from the SQL preview.
func (m *Model) Key(key string, width, height int) bool {
	m.problem = ""
	if key == "shift+tab" {
		if m.stage == preview {
			m.stage = m.prior
		} else {
			m.stage = max(projection, m.stage-1)
		}
		return false
	}
	if m.stage == preview {
		if key == "enter" {
			return true
		}
		lines, n := m.previewLines(width, height)
		m.offset = move(key, m.offset, n, max(0, len(lines)-n))
		return false
	}
	f := &m.fields[m.row]
	switch key {
	case "enter", "tab", "ctrl+p":
		if m.stage == projection || m.stage == ordering || key == "ctrl+p" {
			sql, err := m.source()
			if err != nil {
				m.problem = err.Error()
				return false
			}
			m.draft.SQL, m.offset = sql, 0
		}
		if key == "ctrl+p" || m.stage == ordering {
			m.prior, m.stage = m.stage, preview
		} else {
			m.stage++
		}
	case "t":
		if m.stage == filters {
			f.kind = (f.kind + 1) % len(types)
		}
	case "left", "right", "space":
		cycle := func(value, count int) int {
			if key == "left" {
				return (value + count - 1) % count
			}
			return (value + 1) % count
		}
		switch m.stage {
		case projection:
			f.output = cycle(f.output, len(outputs))
		case filters:
			f.operator = cycle(f.operator, len(operators))
		case ordering:
			if f.output == 0 {
				m.problem = "select this column first"
			} else {
				f.order = cycle(f.order, len(directions))
			}
		}
	default:
		m.row = move(key, m.row, max(1, height-8), len(m.fields)-1)
	}
	return false
}

func move(key string, row, page, last int) int {
	switch key {
	case "up", "k":
		row--
	case "down", "j":
		row++
	case "pgup":
		row -= page
	case "pgdown":
		row += page
	case "home":
		row = 0
	case "end":
		row = last
	}
	return max(0, min(row, last))
}
