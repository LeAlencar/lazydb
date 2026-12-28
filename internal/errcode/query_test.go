package errcode

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5/pgconn"
	mssql "github.com/microsoft/go-mssqldb"
	"github.com/sijms/go-ora/v2/network"
)

func TestQueryDiagnostics(t *testing.T) {
	const private = "private_value\x1b[2J\r\nSQLSTATE 42501 near SELECT"
	for _, tc := range []struct {
		err      error
		code     Code
		category string
	}{
		{&pgconn.PgError{Code: "42601", Hint: private, Detail: private}, InvalidInput, "syntax"},
		{&pgconn.PgError{Code: "42P01", Message: private}, Failed, "missing_object"},
		{&pgconn.PgError{Code: "42703"}, Failed, "missing_object"},
		{&pgconn.PgError{Code: "42702"}, Failed, "ambiguous_column"},
		{&pgconn.PgError{Code: "42501"}, PermissionDenied, "permission_denied"},
		{&pgconn.PgError{Code: "57014", Message: "statement timeout"}, Cancelled, "cancelled"},
		{&pgconn.PgError{Code: "40001"}, Busy, "busy"},
		{&pgconn.PgError{Code: "22012"}, Failed, "division_by_zero"},
		{&pgconn.PgError{Code: "42P14"}, Failed, "unknown"},
		{InvalidInput.Wrap(&pgconn.PgError{Code: "42P14"}), InvalidInput, "invalid_input"},
		{&mysql.MySQLError{Number: 1064, Message: private}, InvalidInput, "syntax"},
		{&mysql.MySQLError{Number: 1146}, Failed, "missing_object"},
		{&mysql.MySQLError{Number: 1052}, Failed, "ambiguous_column"},
		{&mysql.MySQLError{Number: 3024}, Timeout, "timeout"},
		{&mysql.MySQLError{Number: 1969}, Timeout, "timeout"},
		{&mysql.MySQLError{Number: 1142}, PermissionDenied, "permission_denied"},
		{mssql.Error{Number: 102, LineNo: 1, Message: private}, InvalidInput, "syntax"},
		{&mssql.Error{Number: 208}, Failed, "missing_object"},
		{mssql.Error{Number: 209}, Failed, "ambiguous_column"},
		{mssql.Error{Number: 1222}, Busy, "busy"},
		{mssql.Error{Number: 229}, PermissionDenied, "permission_denied"},
		{&network.OracleError{ErrCode: 907, ErrMsg: private}, InvalidInput, "syntax"},
		{network.NewOracleError(942), Failed, "missing_object"},
		{network.NewOracleError(918), Failed, "ambiguous_column"},
		{network.NewOracleError(1031), PermissionDenied, "permission_denied"},
		{ClickHouseQuery(InvalidInput, "62"), InvalidInput, "syntax"},
		{ClickHouseQuery(Failed, "60"), Failed, "missing_object"},
		{ClickHouseQuery(PermissionDenied, "60"), PermissionDenied, "permission_denied"},
		{ClickHouseQuery(Failed, private), Failed, "unknown"},
		{context.DeadlineExceeded, Timeout, "timeout"},
		{context.Canceled, Cancelled, "cancelled"},
		{errors.New("syntax error, ambiguous column, timeout, ORA-00942 " + private), Failed, "unknown"},
	} {
		d := Diagnose(fmt.Errorf("%s: %w", private, tc.err), private)
		if d.Code != tc.code || d.Category != tc.category || d.Position != 0 ||
			d.Hint == "" || d.Message == "" || Classify(d, InvalidProfile) != tc.code {
			t.Errorf("%T: got %+v, want %s / %s", tc.err, d.Fields(), tc.code, tc.category)
		}
		data, err := json.Marshal(d.Fields())
		if err != nil || strings.Contains(string(data)+d.Error(), "private") || strings.ContainsAny(d.Error(), "\x1b\r\n") {
			t.Errorf("unsafe diagnostic for %T", tc.err)
		}
		if _, present := d.Fields()["retryable"]; present != (tc.code == Busy) {
			t.Errorf("unexpected retry advice for %s", d.Category)
		}
	}
}

func TestQueryPosition(t *testing.T) {
	for _, tc := range []struct {
		sql          string
		position     int32
		line, column int
	}{
		{"東京", 1, 1, 1},
		{"東京", 3, 1, 3},
		{"東京\r\n😀e\u0301 ?", 9, 2, 5},
		{"a\n", 3, 2, 1},
		{"東京", 4, 0, 0},
		{"SQL", 0, 0, 0},
		{"SQL", -1, 0, 0},
		{"x\xff", 1, 0, 0},
		{"x\x00", 2, 0, 0},
		{"", 1, 0, 0},
	} {
		pg := &pgconn.PgError{Code: "42601", Position: tc.position, InternalPosition: 1, InternalQuery: "private"}
		d := Diagnose(pg, tc.sql)
		if d.Line != tc.line || d.Column != tc.column || d.SQLState != "42601" ||
			(tc.line > 0 && d.Position != int(tc.position)) {
			t.Errorf("position %d in %q: %v", tc.position, tc.sql, d.Fields())
		}
		for _, name := range []string{"position", "line", "column"} {
			if _, ok := d.Fields()[name]; ok != (tc.line > 0) {
				t.Errorf("unexpected %s presence: %v", name, d.Fields())
			}
		}
	}
	if d := Diagnose(&pgconn.PgError{Code: "A\nB\x1bC", Message: "private"}, "sql"); d.SQLState != "" {
		t.Fatal("invalid SQLSTATE passed through")
	}
	conflict := errors.Join(&pgconn.PgError{Code: "42702", Position: 1}, &pgconn.PgError{Code: "42703", Position: 2})
	if d := Diagnose(conflict, "SELECT 1"); d.Category != "unknown" || d.Position != 0 || d.SQLState != "" {
		t.Fatal("picked one of two conflicting diagnoses")
	}
}
