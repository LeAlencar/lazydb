package errcode

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgconn"
)

// Diagnostic is a display-safe query failure. It retains neither the cause
// nor the statement. Category refines the existing code and retry contract.
type Diagnostic struct {
	Code                    Code
	Category, Message, Hint string
	SQLState                string
	Position, Line, Column  int
}

var queryAdvice = map[string]struct{ message, hint string }{
	"syntax":            {"SQL syntax error", "Check punctuation, quotes and clause order for this database."},
	"missing_object":    {"Object not found or not visible", "Check the schema, spelling and case against the visible catalog."},
	"ambiguous_column":  {"Ambiguous column", "Qualify the column with its table name or alias."},
	"division_by_zero":  {"Division by zero", "Check the divisor and decide how to handle zero values."},
	"invalid_input":     {"Statement rejected", "Check the driver's single-statement and read-only restrictions."},
	"permission_denied": {"Permission denied", "Check the active role, read-only mode and required privileges."},
	"timeout":           {"Query timed out", "Narrow the request or review the deadline."},
	"cancelled":         {"Query cancelled", "Stop and check the outcome before continuing."},
	"busy":              {"Database contention", "Wait before retrying and repeat only operations known to be safe."},
	"connection_failed": {"Database connection failed", "Reconnect and verify the outcome before continuing."},
	"unknown":           {"Query failed", "Check the statement, object names and types. Review database logs if available."},
}

func QueryCategories() []string { return slices.Sorted(maps.Keys(queryAdvice)) }

func (d Diagnostic) Error() string {
	text := d.Message
	if d.Position > 0 {
		text += fmt.Sprintf(" at line %d, column %d", d.Line, d.Column)
	}
	return text + ". " + d.Hint
}

func (d Diagnostic) Fields() map[string]any {
	fields := d.Code.Fields()
	fields["category"], fields["hint"] = d.Category, d.Hint
	if d.Position > 0 {
		fields["position"], fields["line"], fields["column"] = d.Position, d.Line, d.Column
	}
	return fields
}

func diagnostic(code Code, category string) Diagnostic {
	if category == "" {
		category = string(code)
	}
	advice, ok := queryAdvice[category]
	if !ok {
		category, advice = "unknown", queryAdvice["unknown"]
	}
	return Diagnostic{Code: code, Category: category, Message: advice.message, Hint: advice.hint}
}

var sqlState = regexp.MustCompile(`^[0-9A-Z]{5}$`)

// Diagnose operates only on typed errors and driver codes. Never parse error
// text, even for engines that put the location or object name in the message.
func Diagnose(err error, statement string) Diagnostic {
	code, category := classify(err, Failed)
	d := diagnostic(code, category)
	if pg, ok := errors.AsType[*pgconn.PgError](err); ok {
		// A joined failure can contain positions from different statements.
		// The first matching PgError alone cannot identify the right one.
		if joined, ok := errors.AsType[interface {
			error
			Unwrap() []error
		}](err); ok && len(joined.Unwrap()) > 1 {
			return diagnostic(code, "")
		}
		if sqlState.MatchString(pg.Code) {
			d.SQLState = pg.Code
		}
		if code != Cancelled && code != Timeout {
			d.locate(statement, int(pg.Position))
		}
	}
	return d
}

// pgwire Position counts Unicode code points from 1. The server can point
// just past the final character. Never clamp a stale or internal offset.
func (d *Diagnostic) locate(sql string, position int) {
	if position < 1 || sql == "" || !utf8.ValidString(sql) || strings.IndexByte(sql, 0) >= 0 {
		return
	}
	line, column, next := 1, 1, 1
	for _, r := range sql {
		if next == position {
			break
		}
		next++
		if r == '\n' {
			line, column = line+1, 1
		} else {
			column++
		}
	}
	if next == position {
		d.Position, d.Line, d.Column = position, line, column
	}
}

// ClickHouseQuery preserves the HTTP classification and discards the header.
func ClickHouseQuery(code Code, exception string) Diagnostic {
	if code == Failed || code == InvalidInput {
		switch exception {
		case "62":
			return diagnostic(code, "syntax")
		case "47", "60", "81":
			return diagnostic(code, "missing_object")
		case "352":
			return diagnostic(code, "ambiguous_column")
		}
	}
	return diagnostic(code, "")
}
