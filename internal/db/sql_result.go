package db

import (
	"context"
	"database/sql"
	"encoding/hex"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// SQLQuerier is implemented by a database/sql pool, connection and transaction.
type SQLQuerier interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func sqlResult(ctx context.Context, q SQLQuerier, statement string, limit int, args ...any) (*QueryResult, error) {
	return scanSQLResult(ctx, q, false, statement, limit, args...)
}

// The SQLite driver uses []byte exclusively for dynamic BLOB values.
// Other drivers also use []byte to transport ordinary text and numbers.
func scanSQLResult(ctx context.Context, q SQLQuerier, sqlite bool, statement string, limit int, args ...any) (*QueryResult, error) {
	return readOptions{limit: limit, args: args}.sqlResult(ctx, q, sqlite, statement)
}

func (out readOptions) sqlResult(ctx context.Context, q SQLQuerier, sqlite bool, statement string) (*QueryResult, error) {
	queryCtx := ctx
	var stop context.CancelFunc
	if out.consume != nil {
		queryCtx, stop = context.WithCancel(ctx)
		defer stop()
	}
	rows, err := q.QueryContext(queryCtx, statement, out.args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	if out.labels != nil {
		if len(out.labels) != len(cols) {
			return nil, fmt.Errorf("SQL Server returned %d columns, expected %d", len(cols), len(out.labels))
		}
		cols = out.labels
	}
	types, err := rows.ColumnTypes()
	if err != nil {
		return nil, err
	}
	r := &QueryResult{Columns: cols, Numeric: make([]bool, len(cols))}
	if len(cols) == 0 {
		r.Command = "Statement completed"
	}
	values := make([]any, len(cols))
	dest := make([]any, len(cols))
	binary := make([]bool, len(cols))
	for i, t := range types {
		dest[i] = &values[i]
		name := strings.TrimPrefix(strings.ToUpper(t.DatabaseTypeName()), "UNSIGNED ")
		name, _, _ = strings.Cut(name, "(")
		switch name {
		case "INT", "INTEGER", "INT2", "INT4", "INT8", "BIGINT", "MEDIUMINT", "SMALLINT", "TINYINT", "NUMBER", "NUMERIC", "DECIMAL", "REAL", "DOUBLE", "DOUBLE PRECISION", "FLOAT", "MONEY", "SMALLMONEY",
			"UTINYINT", "USMALLINT", "UINTEGER", "UBIGINT", "HUGEINT", "UHUGEINT", "BIGNUM":
			r.Numeric[i] = true
		case "ROWVERSION", "BINARY", "VARBINARY", "IMAGE", "RAW", "LONG RAW", "LONGRAW", "OCIBLOBLOCATOR", "BLOB", "TINYBLOB", "MEDIUMBLOB", "LONGBLOB":
			binary[i] = true
		}
	}
	r, err = out.scan(ctx, rows.Next, r, func(r *QueryResult) error {
		if err := rows.Scan(dest...); err != nil {
			return err
		}
		row := make([]string, len(cols))
		nulls := make([]bool, len(cols))
		var opaque []binaryEncoding
		for i, v := range values {
			switch v := v.(type) {
			case nil:
				nulls[i] = true
			case string:
				row[i] = v
			case []byte:
				if !sqlite && len(v) == 16 && (types[i].DatabaseTypeName() == "UNIQUEIDENTIFIER" || types[i].DatabaseTypeName() == "UUID") {
					row[i] = fmt.Sprintf("%x-%x-%x-%x-%x", v[:4], v[4:6], v[6:8], v[8:10], v[10:])
					continue
				}
				hexValue := binary[i] || !utf8.Valid(v) || (len(v) == 8 && types[i].DatabaseTypeName() == "TIMESTAMP")
				if sqlite || hexValue || rawByteType(types[i].DatabaseTypeName()) {
					if opaque == nil {
						opaque = make([]binaryEncoding, len(cols))
					}
					opaque[i] = rawBytes
				}
				if hexValue {
					opaque[i] = hexBytes
					row[i] = "0x" + hex.EncodeToString(v)
				} else {
					row[i] = string(v)
				}
			case time.Time:
				row[i] = v.Format(time.RFC3339Nano)
			default:
				switch v.(type) {
				case int64, float64:
					r.Numeric[i] = true
				}
				row[i] = fmt.Sprint(v)
			}
		}
		if opaque != nil && r.binary == nil {
			r.binary = make([][]binaryEncoding, len(r.Rows))
		}
		if r.binary != nil {
			r.binary = append(r.binary, opaque)
		}
		r.Rows = append(r.Rows, row)
		r.Nulls = append(r.Nulls, nulls)
		return nil
	})
	if stop != nil && (err != nil || r.Truncated) {
		// Cancel before Close so the driver needn't drain the remaining rows.
		stop()
		return r, err
	}
	if err != nil {
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return r, nil
}
