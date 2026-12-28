package db

import (
	"context"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/lealencar/lazydb/internal/errcode"
	mssql "github.com/microsoft/go-mssqldb"
)

var (
	errSQLServerSelect    = errors.New("SQL Server read-only mode requires one SELECT without INTO, remote rowsets or sequence calls")
	errSQLServerStatement = errors.New("expected one complete SQL Server statement")
	sqlServerWord         = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_@$#]*`)
)

// T-SQL allows consecutive statements without a semicolon. Keep user SQL
// inside a single derived table, where the server only accepts a query
// expression. Check the delimiters before composing that expression.
func sqlServerStatement(src string, readOnly bool) (string, error) {
	if !utf8.ValidString(src) || strings.ContainsRune(src, 0) {
		return "", errSQLServerStatement
	}
	var text strings.Builder
	var depth int
	var started, ended, ordered, offset, top bool
	var prior string
	for i := 0; i < len(src); {
		start := i
		switch {
		case strings.HasPrefix(src[i:], "--"):
			i += 2
			for i < len(src) && src[i] != '\n' && src[i] != '\r' {
				i++
			}
			text.WriteByte(' ')
			continue
		case strings.HasPrefix(src[i:], "/*"):
			i += 2
			level := 1
			for level > 0 {
				switch {
				case i >= len(src):
					return "", errSQLServerStatement
				case strings.HasPrefix(src[i:], "/*"):
					level++
					i += 2
				case strings.HasPrefix(src[i:], "*/"):
					level--
					i += 2
				default:
					i++
				}
			}
			text.WriteByte(' ')
			continue
		case strings.ContainsRune(" \r\n\t", rune(src[i])):
			text.WriteByte(src[i])
			i++
			continue
		case ended:
			return "", errSQLServerStatement
		}

		var word string
		switch ch := src[i]; ch {
		case '\'', '"', '[':
			if ch == '[' {
				ch = ']'
			}
			i++
			for {
				if i >= len(src) {
					return "", errSQLServerStatement
				}
				i++
				if src[i-1] == ch {
					if i >= len(src) || src[i] != ch {
						break
					}
					i++
				}
			}
		case '(':
			depth++
			i++
		case ')':
			depth--
			i++
			if depth < 0 {
				return "", errSQLServerStatement
			}
		case ';':
			if !started {
				return "", errSQLServerStatement
			}
			ended = true
			i++
			continue
		default:
			word = strings.ToUpper(sqlServerWord.FindString(src[i:]))
			i += max(1, len(word))
		}
		if readOnly && !started && word != "SELECT" {
			return "", errSQLServerSelect
		}
		started = true
		if !readOnly {
			continue
		}
		switch word {
		case "OPENQUERY", "OPENROWSET", "OPENDATASOURCE", "INTO", "EXEC", "EXECUTE", "INSERT", "UPDATE", "DELETE", "MERGE":
			return "", errSQLServerSelect
		case "NEXT":
			if prior != "FETCH" {
				return "", errSQLServerSelect
			}
		case "BY":
			if depth == 0 && prior == "ORDER" {
				ordered = true
			}
		case "OFFSET":
			if depth == 0 {
				offset = true
			}
		case "TOP":
			if depth == 0 {
				top = true
			}
		}
		prior = word
		text.WriteString(src[start:i])
	}
	if !started || depth != 0 {
		return "", errSQLServerStatement
	}
	if !readOnly {
		return src, nil
	}
	// A derived table can only have ORDER BY with TOP or OFFSET.
	if ordered && !top && !offset {
		text.WriteString(" OFFSET 0 ROWS")
	}
	return strings.TrimSpace(text.String()), nil
}

func (s *sqlServer) ReadQuery(ctx context.Context, statement string, limit int) (*QueryResult, error) {
	return s.readQuery(ctx, statement, readOptions{limit: limit})
}

func (s *sqlServer) readQuery(ctx context.Context, statement string, out readOptions) (*QueryResult, error) {
	query, err := sqlServerStatement(statement, true)
	if err != nil {
		return nil, errcode.InvalidInput.Wrap(err)
	}
	// Keep metadata and execution on one connection and roll back on every exit.
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	if out.orderedPage {
		// Only the catalog-quoted page builder sets this flag. Its SELECT
		// must keep ORDER BY on the outermost query to guarantee row order.
		return out.sqlResult(ctx, tx, false, query)
	}

	// SQL Server requires unique, non-empty derived column names. Ask the
	// server for metadata without running the statement, then restore its
	// original labels after fetching the rows through generated aliases.
	// Metadata needs the same positional parameters as execution. Only
	// generated names and fixed SQL types go into the declaration.
	declarations := make([]string, len(out.args))
	for i, arg := range out.args {
		var typ string
		switch arg.(type) {
		case string:
			typ = "nvarchar(max)"
		case int64:
			typ = "bigint"
		case bool:
			typ = "bit"
		default:
			return nil, errors.New("unsupported SQL Server parameter type")
		}
		declarations[i] = BindMarker("sqlserver", i+1) + " " + typ
	}
	rows, err := tx.QueryContext(ctx, `
		SELECT COALESCE(name, ''), COALESCE(error_message, ''), COALESCE(error_number, 0)
		FROM sys.dm_exec_describe_first_result_set(@p1, NULLIF(@p2, N''), 0)
		ORDER BY column_ordinal`, query, strings.Join(declarations, ", "))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var labels, aliases []string
	for rows.Next() {
		var label, message string
		var number int32
		if err := rows.Scan(&label, &message, &number); err != nil {
			return nil, err
		}
		if message != "" {
			// The metadata message can contain SQL and bound values.
			return nil, errcode.Diagnose(mssql.Error{Number: number}, "")
		}
		labels = append(labels, label)
		aliases = append(aliases, fmt.Sprintf("c%d", len(labels)))
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(aliases) == 0 {
		return nil, errcode.InvalidInput.Wrap(errSQLServerSelect)
	}
	top := ""
	if out.limited() && out.limit < math.MaxInt {
		top = fmt.Sprintf(" TOP (%d)", out.limit+1)
	}
	wrapped := fmt.Sprintf("SELECT%s * FROM (\n%s\n) AS lazydb (%s)", top, query, strings.Join(aliases, ","))
	out.labels = labels
	return out.sqlResult(ctx, tx, false, wrapped)
}
