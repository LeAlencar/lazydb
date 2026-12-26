package db

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	mssql "github.com/microsoft/go-mssqldb"
)

// RelatedRow reads at most two non-key fields from one parent row. Identifiers
// come from the catalog. Row values are always passed as driver parameters.
func RelatedRow(ctx context.Context, b Backend, key ForeignKey, values []string) (*QueryResult, error) {
	if len(values) == 0 || len(values) != len(key.Columns) || len(values) != len(key.References) {
		return nil, errors.New("incomplete foreign key")
	}
	var q SQLQuerier
	var quote func(string) string
	prefix, suffix, param := "SELECT ", " LIMIT 1", "?"
	switch backend := b.(type) {
	case *postgresBackend:
		quote = func(s string) string { return pgx.Identifier{s}.Sanitize() }
		param = "$%d"
	case *sqliteBackend:
		q, quote = backend.db, sqliteIdent
	case *mysqlBackend:
		q, quote = backend.pool, mysqlQuote
	case *sqlServer:
		q, quote = backend.db, mssql.TSQLQuoter{}.ID
		prefix, suffix, param = "SELECT TOP (1) ", "", "@p%d"
	case *oracleBackend:
		q, quote = backend.pool, oracleQuote
		suffix, param = " FETCH FIRST 1 ROW ONLY", ":%d"
	default:
		return nil, errors.New("related rows unavailable")
	}
	columns, err := b.DescribeTable(ctx, key.Schema, key.Table)
	if err != nil {
		return nil, err
	}
	var fields []string
	for _, c := range columns {
		if slices.Contains(key.References, c.Name) {
			continue
		}
		fields = append(fields, quote(c.Name))
		if len(fields) == 2 {
			break
		}
	}
	if len(fields) == 0 {
		return nil, nil
	}
	where, args := make([]string, len(values)), make([]any, len(values))
	for i, name := range key.References {
		marker := param
		if param != "?" {
			marker = fmt.Sprintf(param, i+1)
		}
		where[i] = quote(name) + " = " + marker
		args[i] = values[i]
	}
	statement := prefix + strings.Join(fields, ", ") + " FROM " + quote(key.Schema) + "." + quote(key.Table) + " WHERE " + strings.Join(where, " AND ") + suffix
	if pg, ok := b.(*postgresBackend); ok {
		return query(ctx, pg, statement, 1, nil, args...)
	}
	return sqlResult(ctx, q, statement, 1, args...)
}
