package cli

import (
	"bytes"
	"context"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/lealencar/lazydb/internal/export"
	"modernc.org/sqlite"
)

// SQLite functions are registered process-wide, including across -count runs.
var reportFaults sync.Map // test name -> func() error

func init() {
	sqlite.MustRegisterScalarFunction("lazydb_report_fault", 1, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
		fault, ok := reportFaults.Load(args[0])
		if !ok {
			return nil, errors.New("unknown report fault")
		}
		return "private_value", fault.(func() error)()
	})
}

func TestInterruptedReportCLI(t *testing.T) {
	for _, tc := range []struct {
		mode         string
		row, flushed int
	}{{"cancel", 257, 256}, {"cancel at cap", 257, 256}, {"cancel with contract", 257, 256}, {"driver", 257, 256}, {"before flush", 2, 0}} {
		t.Run(tc.mode, func(t *testing.T) {
			isolatedCLI(t)
			dir := t.TempDir()
			csv, html := filepath.Join(dir, "rows.csv"), filepath.Join(dir, "rows.html")
			args := []string{"--demo", "report", "--mask", "secret", "--csv", csv, "--html", html, "--json"}
			if tc.mode == "cancel with contract" {
				args = append(args, "--contract", saveContract(t, `{"version":2,"columns":[
					{"label":"id","types":["integer"],"nullable":false},
					{"label":"secret","types":["text"],"nullable":false}],"unique":[[1,2]]}`))
			}
			sql := fmt.Sprintf(`WITH RECURSIVE seq(n) AS (
				VALUES(1) UNION ALL SELECT n+1 FROM seq WHERE n < 300
			) SELECT n AS id, CASE WHEN n=%d THEN lazydb_report_fault('%s')
				ELSE 'private_value' END AS secret FROM seq`, tc.row, t.Name())
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			calls := 0
			reportFaults.Store(t.Name(), func() error {
				calls++
				if calls > 1 {
					return nil
				}
				for _, path := range []string{csv, html} {
					data, err := os.ReadFile(path)
					if err != nil || bytes.Count(data, []byte("[REDACTED]")) != tc.flushed || bytes.Contains(data, []byte("private_value")) {
						t.Error("unexpected number of flushed rows or unmasked data before interruption")
					}
				}
				if strings.HasPrefix(tc.mode, "cancel") {
					cancel()
					return nil
				}
				return errors.New("private_value password=private_password")
			})
			defer reportFaults.Delete(t.Name())

			var stdout, stderr bytes.Buffer
			first := args
			if tc.mode == "cancel at cap" {
				first = append(first, "--limit", "256", "--require-complete")
			}
			if code := Run(ctx, "test", first, strings.NewReader(sql), &stdout, &stderr); code != 1 || stdout.Len() != 0 || calls != 1 {
				t.Fatal("expected a failed report without a receipt")
			}
			if strings.HasPrefix(tc.mode, "cancel") {
				checkErrorCode(t, stderr.String(), "cancelled", "stop")
			} else {
				checkErrorCode(t, stderr.String(), "operation_failed", "stop")
			}
			if strings.Contains(stderr.String(), "private_") {
				t.Error("report error exposed row or credential data")
			}
			if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
				t.Fatal("interrupted report left partial files")
			}
			checkReportFilesClosed(t, dir)

			out, _ := run(t, sql, 0, args...)
			var receipt export.Summary
			if json.Unmarshal([]byte(out), &receipt) != nil || receipt.RowCount != 300 || receipt.Truncated ||
				len(receipt.Files) != 2 || calls != 2 || strings.Contains(out, "private_") {
				t.Fatal("failed to reuse both paths for the next complete report")
			}
		})
	}
}

// On Linux unlink succeeds even when an output is still open. Inspect only
// descriptors pointing into this run's directory, independent of other tests.
func checkReportFilesClosed(t *testing.T, dir string) {
	t.Helper()
	if runtime.GOOS != "linux" {
		return
	}
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	fds, err := os.ReadDir("/proc/self/fd")
	if errors.Is(err, os.ErrNotExist) {
		return // procfs is optional
	}
	if err != nil {
		t.Fatal(err)
	}
	for _, fd := range fds {
		target, err := os.Readlink(filepath.Join("/proc/self/fd", fd.Name()))
		if err == nil && strings.HasPrefix(target, dir+string(os.PathSeparator)) {
			t.Fatal("interrupted report still has an output file open")
		}
	}
}
