package db

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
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
	return scanSQLResult(ctx, d.pool, d.driver == "sqlite", statement, limit, args...)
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
		terms = append(terms, name+" = "+d.bind(len(args)))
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
	return v.page(ctx, b, schema, table, cols, size, page, PageCursor{}, false)
}

// BrowsePage fetches one extra row to decide if another page is available,
// independently of an exact count. The extra row is never returned.
func (v TableQuery) BrowsePage(ctx context.Context, b Backend, schema, table string, cols []ColumnInfo, size, page int, cursor PageCursor) (*QueryResult, error) {
	return v.page(ctx, b, schema, table, cols, size, page, cursor, true)
}

func (v TableQuery) page(ctx context.Context, b Backend, schema, table string, cols []ColumnInfo, size, page int, cursor PageCursor, lookahead bool) (*QueryResult, error) {
	if size <= 0 || size == math.MaxInt || page < 0 || page > math.MaxInt/size {
		return nil, errors.New("invalid page bounds")
	}
	d, err := browserFor(b)
	if err != nil {
		return nil, err
	}
	colsInOrder, err := v.ordering(cols)
	if err != nil {
		return nil, err
	}
	from, args := d.from(schema, table, v.Filters)
	offset, limit := size*page, size
	if lookahead {
		limit++
	}
	reverse := false
	if cursor.matches(colsInOrder) {
		condition, params := d.seek(cursor, args)
		if len(v.Filters) == 0 {
			from += " WHERE "
		} else {
			from += " AND "
		}
		from += "(" + condition + ")"
		args, offset, reverse = params, 0, cursor.backward
	}
	var order []string
	for _, c := range colsInOrder {
		term := d.quote(c.info.Name)
		if c.desc != reverse {
			term += " DESC"
		}
		order = append(order, term)
	}
	if len(order) == 0 {
		switch d.driver {
		case "sqlserver":
			order = []string{"(SELECT NULL)"}
		case "oracle":
			order = []string{"ROWID"}
		}
	}
	readPage := func(order []string) (*QueryResult, error) {
		statement := "SELECT *" + from
		if len(order) > 0 {
			statement += " ORDER BY " + strings.Join(order, ", ")
		}
		if d.driver == "sqlserver" || d.driver == "oracle" {
			statement += fmt.Sprintf(" OFFSET %d ROWS FETCH NEXT %d ROWS ONLY", offset, limit)
		} else {
			statement += fmt.Sprintf(" LIMIT %d OFFSET %d", limit, offset)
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
	if err == nil && reverse {
		slices.Reverse(result.Rows)
		slices.Reverse(result.Nulls)
		slices.Reverse(result.binary)
		// The cursor was the first row of the following page. The extra
		// row from this descending scan belongs to an earlier page.
		result.Truncated = true
	}
	return result, err
}
