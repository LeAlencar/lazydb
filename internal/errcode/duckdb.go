//go:build duckdb && cgo && (((linux || darwin) && (amd64 || arm64)) || (windows && amd64))

package errcode

import (
	"errors"

	"github.com/duckdb/duckdb-go/v2"
)

func duckDBCategory(err error) string {
	if e, ok := errors.AsType[*duckdb.Error](err); ok {
		switch e.Type {
		case duckdb.ErrorTypeParser, duckdb.ErrorTypeSyntax:
			return "syntax"
		case duckdb.ErrorTypePermission:
			return "permission_denied"
		case duckdb.ErrorTypeInterrupt:
			return "cancelled"
		case duckdb.ErrorTypeDivideByZero:
			return "division_by_zero"
		}
	}
	// Binder and catalog errors have multiple possible causes.
	return ""
}
