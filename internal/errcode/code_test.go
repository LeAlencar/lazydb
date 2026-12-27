package errcode

import (
	"context"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5/pgconn"
	mssql "github.com/microsoft/go-mssqldb"
	"github.com/sijms/go-ora/v2/network"
)

func TestClassify(t *testing.T) {
	const private = "SELECT 'private_value' FROM private_table"
	for _, tc := range []struct {
		err  error
		want Code
	}{
		{context.Canceled, Cancelled},
		{context.DeadlineExceeded, Timeout},
		{os.ErrDeadlineExceeded, Timeout},
		{driver.ErrBadConn, ConnectionFailed},
		{&os.PathError{Op: "open", Path: "/private/data", Err: os.ErrPermission}, PermissionDenied},
		{os.ErrExist, Failed}, // Only an export destination is an export conflict.
		{ExportConflict.Wrap(os.ErrExist), ExportConflict},
		{&pgconn.PgError{Code: "42501", Message: private}, PermissionDenied},
		{&pgconn.PgError{Code: "57014"}, Cancelled},
		{&pgconn.PgError{Code: "40001"}, Busy},
		{&mysql.MySQLError{Number: 1142, Message: private}, PermissionDenied},
		{&mysql.MySQLError{Number: 1213}, Busy},
		{&mysql.MySQLError{Number: 1969}, Timeout},
		{mssql.Error{Number: 229, Message: private}, PermissionDenied},
		{&mssql.Error{Number: 1205}, Busy},
		{&network.OracleError{ErrCode: 1031, ErrMsg: private}, PermissionDenied},
		{network.NewOracleError(1013), Cancelled},
		{network.NewOracleError(60), Busy},
		{network.NewOracleError(942), Failed},
		{errors.New("permission denied, timeout, deadlock, ORA-01031, SQLSTATE 42501"), Failed},
		{&pgconn.PgError{Code: "XXXXX", Message: "deadlock detected"}, Failed},
	} {
		wrapped := fmt.Errorf("%s: %w", private, tc.err)
		got := Classify(errors.Join(wrapped), Failed)
		if got != tc.want {
			t.Errorf("%T: got %s, want %s", tc.err, got, tc.want)
		}
		redacted := Redact(wrapped, "safe")
		if redacted.Error() != "safe" || errors.Is(redacted, tc.err) || Classify(redacted, InvalidInput) != tc.want {
			t.Errorf("redaction lost code or kept cause for %T", tc.err)
		}
	}
}

func TestBoundedFields(t *testing.T) {
	for _, code := range append(Codes(), Code("/private/path")) {
		fields := code.Fields()
		data, err := json.Marshal(fields)
		retry, present := fields["retryable"]
		if err != nil || strings.Contains(string(data), "private") || fields["action"] == "" ||
			present != (code == Busy) || present && retry != true {
			t.Errorf("unexpected metadata %s", data)
		}
	}
}
