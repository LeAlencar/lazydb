package db

import (
	"errors"
	"regexp"
	"strings"
	"unicode/utf8"
)

var (
	ErrPageShape  = errors.New("paging requires SELECT columns FROM [schema.]table ORDER BY columns [ASC|DESC] with no other clauses")
	ErrPageSchema = errors.New("paging on PostgreSQL requires an explicit schema.table")
	ErrPageOrder  = errors.New("paging requires exact catalog columns and ORDER BY ending in every non-null primary key column, without repeats")
	pageWord      = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*`)
)

type pageSelect struct {
	schema, table string
	columns       []string // nil means *
	order         []string
	desc          []bool
}

// Parse the entire supported grammar. No fragment of the input SQL is spliced
// into the generated statement, including whitespace, comments or literals.
func parsePageSelect(driver, schema, sql string) (pageSelect, error) {
	var q pageSelect
	p := pageParser{driver, strings.TrimSpace(sql)}
	if !utf8.ValidString(sql) || strings.ContainsRune(sql, 0) || !p.take("SELECT") {
		return q, ErrPageShape
	}
	if !p.take("*") {
		for {
			name := p.identifier()
			if name == "" {
				return q, ErrPageShape
			}
			q.columns = append(q.columns, name)
			if !p.take(",") {
				break
			}
		}
	}
	if !p.take("FROM") {
		return q, ErrPageShape
	}
	q.schema, q.table = schema, p.identifier()
	if p.take(".") {
		q.schema, q.table = q.table, p.identifier()
	} else if driver == "postgres" {
		// A search_path can resolve a different table than DefaultSchema.
		return q, ErrPageSchema
	} else if driver == "cockroachdb" {
		return q, ErrPageShape
	}
	if q.schema == "" || q.table == "" || !p.take("ORDER") || !p.take("BY") {
		return q, ErrPageShape
	}
	for {
		name := p.identifier()
		if name == "" {
			return q, ErrPageShape
		}
		q.order = append(q.order, name)
		q.desc = append(q.desc, !p.take("ASC") && p.take("DESC"))
		if !p.take(",") {
			break
		}
	}
	p.take(";")
	if p.rest != "" {
		return q, ErrPageShape
	}
	return q, nil
}

type pageParser struct{ driver, rest string }

func (p *pageParser) take(token string) bool {
	if len(token) == 1 {
		if !strings.HasPrefix(p.rest, token) {
			return false
		}
	} else if !strings.EqualFold(pageWord.FindString(p.rest), token) {
		return false
	}
	p.rest = strings.TrimSpace(p.rest[len(token):])
	return true
}

func (p *pageParser) identifier() string {
	if name := pageWord.FindString(p.rest); name != "" {
		p.rest = strings.TrimSpace(p.rest[len(name):])
		switch p.driver {
		case "postgres", "cockroachdb":
			return strings.ToLower(name)
		case "oracle":
			return strings.ToUpper(name)
		}
		return name
	}
	open, close := byte('"'), byte('"')
	switch p.driver {
	case "mysql", "mariadb":
		open, close = '`', '`'
	case "sqlserver":
		open, close = '[', ']'
	}
	if len(p.rest) == 0 || p.rest[0] != open {
		return ""
	}
	for i := 1; i < len(p.rest); i++ {
		if p.rest[i] != close {
			continue
		}
		if i+1 < len(p.rest) && p.rest[i+1] == close {
			i++
			continue
		}
		name := strings.ReplaceAll(p.rest[1:i], string(close)+string(close), string(close))
		p.rest = strings.TrimSpace(p.rest[i+1:])
		return name
	}
	return ""
}

// The final terms must be precisely the full primary key, in any permutation.
// A unique index alone can be partial, expression-based or allow multiple NULLs.
func (q pageSelect) statement(d browser, cols []editColumn, offset int64, limit int) (string, []any, error) {
	known := make(map[string]bool, len(cols))
	keys := 0
	for _, c := range cols {
		if c.primary {
			if c.nullable {
				return "", nil, ErrPageOrder
			}
			keys++
		}
		known[c.name] = c.primary
	}
	if keys == 0 || keys > len(q.order) {
		return "", nil, ErrPageOrder
	}
	projection := "*"
	if len(q.columns) != 0 {
		names := make([]string, len(q.columns))
		for i, col := range q.columns {
			if _, ok := known[col]; !ok {
				return "", nil, ErrPageOrder
			}
			names[i] = d.quote(col)
		}
		projection = strings.Join(names, ", ")
	}
	var order, binaryKeys []string
	for i, col := range q.order {
		primary, ok := known[col]
		if !ok || primary != (i >= len(q.order)-keys) {
			return "", nil, ErrPageOrder
		}
		delete(known, col)
		term := d.quote(col)
		if primary && d.driver == "sqlite" {
			// SQLite permits a PK index with a different collation than
			// its column. Break any remaining ties by exact key values.
			binaryKeys = append(binaryKeys, term+" COLLATE BINARY")
		}
		if q.desc[i] {
			term += " DESC"
		}
		order = append(order, term)
	}
	stmt := "SELECT " + projection + " FROM " + d.quote(q.schema) + "." + d.quote(q.table) +
		" ORDER BY " + strings.Join(append(order, binaryKeys...), ", ")
	// Use a server-side bound as well as the readers' one-row lookahead.
	count := int64(limit + 1)
	if d.driver == "oracle" || d.driver == "sqlserver" {
		return stmt + " OFFSET " + d.bind(1) + " ROWS FETCH NEXT " + d.bind(2) + " ROWS ONLY", []any{offset, count}, nil
	}
	return stmt + " LIMIT " + d.bind(1) + " OFFSET " + d.bind(2), []any{count, offset}, nil
}
