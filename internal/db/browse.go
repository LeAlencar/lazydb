package db

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	mssql "github.com/microsoft/go-mssqldb"
	"github.com/sijms/go-ora/v2/network"
)

// Filters are ANDed before pagination. NULL and the literal "NULL" must
// remain distinguishable, including for composite parent keys.
type Filter struct {
	Column, Value string
	Null          bool
}

type TableQuery struct {
	Filters []Filter
	Sort    string
	Desc    bool
}

func (v TableQuery) Active() bool { return len(v.Filters) > 0 || v.Sort != "" }

type browser struct {
	driver string
	quote  func(string) string
	marker string
	pool   SQLQuerier
	pg     *postgresBackend
}

// Use the same identifier quoting and bind syntax for counts, pages and previews.
func browserFor(b Backend) (browser, error) {
	d := browser{marker: "?"}
	switch b := b.(type) {
	case *postgresBackend:
		d.pg, d.marker = b, "$%d"
		d.quote = func(s string) string { return pgx.Identifier{s}.Sanitize() }
	case *mysqlBackend:
		d.pool, d.quote = b.pool, mysqlQuote
	case *sqliteBackend:
		d.pool, d.quote = b.db, sqliteIdent
	case *sqlServer:
		d.pool, d.quote, d.marker = b.db, mssql.TSQLQuoter{}.ID, "@p%d"
	case *oracleBackend:
		d.pool, d.quote, d.marker = b.pool, oracleQuote, ":%d"
	default:
		return browser{}, errors.New("table browsing unavailable for this driver")
	}
	d.driver = b.Driver()
	return d, nil
}

func (d browser) read(ctx context.Context, statement string, args []any, limit int) (*QueryResult, error) {
	if d.pg != nil {
		return query(ctx, d.pg, statement, limit, nil, args...)
	}
	return sqlResult(ctx, d.pool, statement, limit, args...)
}

func (d browser) from(schema, table string, filters []Filter) (string, []any) {
	from := " FROM " + d.quote(schema) + "." + d.quote(table)
	var terms []string
	var args []any
	for _, f := range filters {
		name := d.quote(f.Column)
		if f.Null {
			terms = append(terms, name+" IS NULL")
			continue
		}
		args = append(args, f.Value)
		marker := d.marker
		if marker != "?" {
			marker = fmt.Sprintf(marker, len(args))
		}
		terms = append(terms, name+" = "+marker)
	}
	if len(terms) > 0 {
		from += " WHERE " + strings.Join(terms, " AND ")
	}
	return from, args
}

func (v TableQuery) Count(ctx context.Context, b Backend, schema, table string) (int, error) {
	if len(v.Filters) == 0 {
		return b.CountRows(ctx, schema, table)
	}
	d, err := browserFor(b)
	if err != nil {
		return 0, err
	}
	count := "COUNT(*)"
	if d.driver == "sqlserver" {
		count = "COUNT_BIG(*)"
	}
	from, args := d.from(schema, table, v.Filters)
	result, err := d.read(ctx, "SELECT "+count+from, args, 1)
	if err != nil {
		return 0, err
	}
	if len(result.Rows) != 1 || len(result.Rows[0]) != 1 {
		return 0, errors.New("missing row count")
	}
	return strconv.Atoi(result.Rows[0][0])
}

// Page appends the primary key as a stable tiebreaker when sorting.
// Only identifiers from the catalog and fixed SQL syntax enter the statement.
func (v TableQuery) Page(ctx context.Context, b Backend, schema, table string, cols []ColumnInfo, size, page int) (*QueryResult, error) {
	if size <= 0 || page < 0 {
		return nil, errors.New("invalid page bounds")
	}
	d, err := browserFor(b)
	if err != nil {
		return nil, err
	}
	var order []string
	if v.Active() {
		known := make(map[string]bool, len(cols))
		for _, c := range cols {
			known[c.Name] = true
		}
		for _, f := range v.Filters {
			if !known[f.Column] {
				return nil, errors.New("filter column is unavailable")
			}
		}
		if v.Sort != "" {
			if !known[v.Sort] {
				return nil, errors.New("sort column is unavailable")
			}
			term := d.quote(v.Sort)
			if v.Desc {
				term += " DESC"
			}
			order = append(order, term)
		}
	}
	for _, c := range cols {
		if c.IsPrimary && c.Name != v.Sort {
			order = append(order, d.quote(c.Name))
		}
	}
	if len(order) == 0 {
		switch d.driver {
		case "sqlserver":
			order = []string{"(SELECT NULL)"}
		case "oracle":
			order = []string{"ROWID"}
		}
	}
	from, args := d.from(schema, table, v.Filters)
	readPage := func(order []string) (*QueryResult, error) {
		statement := "SELECT *" + from
		if len(order) > 0 {
			statement += " ORDER BY " + strings.Join(order, ", ")
		}
		if d.driver == "sqlserver" || d.driver == "oracle" {
			statement += fmt.Sprintf(" OFFSET %d ROWS FETCH NEXT %d ROWS ONLY", size*page, size)
		} else {
			statement += fmt.Sprintf(" LIMIT %d OFFSET %d", size, size*page)
		}
		return d.read(ctx, statement, args, size)
	}
	result, err := readPage(order)
	// Joined or aggregate Oracle views can lack a usable ROWID.
	var ora *network.OracleError
	if errors.As(err, &ora) && (ora.ErrCode == 1445 || ora.ErrCode == 1446) && len(order) == 1 && order[0] == "ROWID" {
		var fallback []string
		for _, c := range cols {
			switch c.DataType {
			case "BLOB", "CLOB", "NCLOB", "BFILE", "LONG", "LONG RAW", "XMLTYPE", "JSON":
				continue
			}
			fallback = append(fallback, oracleQuote(c.Name))
		}
		if len(fallback) > 0 {
			return readPage(fallback)
		}
	}
	return result, err
}
