package errcode

import (
	"errors"

	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/sijms/go-ora/v2/network"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// Use only typed server diagnostics. A missing or invisible object, for
// example, doesn't establish that access was denied.
// Keep the legacy code for control flow. The second value optionally
// distinguishes a specific query mistake without changing that code.
func driverFailure(err error, fallback Code) (Code, string) {
	if e, ok := errors.AsType[*pgconn.PgError](err); ok {
		switch e.Code {
		case "42501", "28000", "28P01":
			return PermissionDenied, ""
		case "42601":
			return InvalidInput, "syntax"
		case "42P01", "42703", "42883", "3F000":
			return fallback, "missing_object"
		case "42702":
			return fallback, "ambiguous_column"
		case "22012":
			return fallback, "division_by_zero"
		case "25006":
			return InvalidInput, ""
		case "57014":
			return Cancelled, ""
		case "40001", "40P01":
			return Busy, ""
		case "08003", "08006":
			return ConnectionFailed, ""
		}
	}
	// MySQL and MariaDB share this driver.
	if e, ok := errors.AsType[*mysql.MySQLError](err); ok {
		switch e.Number {
		case 1044, 1045, 1142, 1143, 1227, 1370:
			return PermissionDenied, ""
		case 1064:
			return InvalidInput, "syntax"
		case 1149:
			return fallback, "syntax"
		case 1049, 1054, 1146:
			return fallback, "missing_object"
		case 1052:
			return fallback, "ambiguous_column"
		case 1792:
			return InvalidInput, ""
		case 1317:
			return Cancelled, ""
		case 1969, 3024:
			return Timeout, ""
		case 1205, 1213:
			return Busy, ""
		}
	}
	// The SQL Server driver exposes this method on both values and pointers.
	if e, ok := errors.AsType[interface {
		error
		SQLErrorNumber() int32
	}](err); ok {
		switch e.SQLErrorNumber() {
		case 229, 230, 262, 297, 916, 18456:
			return PermissionDenied, ""
		case 102, 156:
			return InvalidInput, "syntax"
		case 207, 208:
			return fallback, "missing_object"
		case 209:
			return fallback, "ambiguous_column"
		case 8134:
			return fallback, "division_by_zero"
		case 1205, 1222:
			return Busy, ""
		}
	}
	if e, ok := errors.AsType[*network.OracleError](err); ok {
		switch e.ErrCode {
		case 1017, 1031, 1045:
			return PermissionDenied, ""
		case 900, 905, 907, 933, 936:
			return InvalidInput, "syntax"
		case 904, 942:
			return fallback, "missing_object"
		case 918:
			return fallback, "ambiguous_column"
		case 1476:
			return fallback, "division_by_zero"
		case 1013:
			return Cancelled, ""
		case 54, 60, 8177:
			return Busy, ""
		case 3113, 3114, 3135:
			return ConnectionFailed, ""
		}
	}
	if e, ok := errors.AsType[*sqlite.Error](err); ok {
		switch e.Code() & 0xff { // low byte of an extended SQLite result
		case sqlite3.SQLITE_AUTH, sqlite3.SQLITE_PERM, sqlite3.SQLITE_READONLY:
			return PermissionDenied, ""
		case sqlite3.SQLITE_INTERRUPT:
			return Cancelled, ""
		case sqlite3.SQLITE_BUSY, sqlite3.SQLITE_LOCKED:
			return Busy, ""
		}
	}
	return fallback, duckDBCategory(err)
}
