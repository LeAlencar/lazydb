package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lealencar/lazydb/internal/testutil"
	"github.com/lealencar/lazydb/internal/testutil/reportpg"
)

// The peer withholds the end of the result. Gate the fault on bytes visible
// in both staged files, independently of socket buffering or driver speed.
func awaitDeliveryBatch(ctx context.Context, t *testing.T) {
	t.Helper()
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	for _, ext := range []string{"csv", "html"} {
		paths, err := filepath.Glob(".lazydb-*." + ext)
		if err != nil || len(paths) != 1 {
			t.Errorf("expected one staged %s before the query", ext)
			return
		}
		for {
			data, err := os.ReadFile(paths[0])
			if err != nil || bytes.Contains(data, []byte("private_value")) {
				t.Errorf("unreadable or unmasked staged %s", ext)
				return
			}
			if bytes.Count(data, []byte("[REDACTED]")) == 256 {
				break
			}
			select {
			case <-ctx.Done():
				t.Errorf("no flushed batch in staged %s", ext)
				return
			case <-tick.C:
			}
		}
	}
}

func TestReportDeliverConnectionLoss(t *testing.T) {
	for _, tc := range []struct {
		name, code, action string
		end                reportpg.End
	}{
		{"server failure", "connection_failed", "reconnect", reportpg.Fatal},
		{"unexpected EOF", "operation_failed", "stop", reportpg.Disconnect},
		{"cancel stalled read", "cancelled", "stop", reportpg.Stall},
	} {
		t.Run(tc.name, func(t *testing.T) {
			isolatedCLI(t)
			dir := testutil.RealTempDir(t)
			t.Chdir(dir)
			saveReportSQL(t, "orders", "SELECT secret FROM orders")
			if err := os.WriteFile("previous.zip", []byte("keep"), 0600); err != nil {
				t.Fatal(err)
			}
			ctx, stop := context.WithTimeout(t.Context(), 5*time.Second)
			defer stop()
			first, cancel := context.WithCancel(ctx)
			defer cancel()
			source := reportpg.Start(t, func(query int32) reportpg.End {
				if query != 1 {
					return reportpg.Complete
				}
				awaitDeliveryBatch(ctx, t)
				if tc.end == reportpg.Stall {
					cancel()
				}
				return tc.end
			})

			// Bound the entire command, including the deferred pool.Close.
			deliver := func(ctxRun context.Context, path string, want int, extra ...string) string {
				t.Helper()
				args := []string{"report", "deliver", "orders", "--dsn", source.DSN, "--json",
					"--mask=secret", "--require-mask=0", "--output-format=csv", "--output-format=html",
					"--limit=257", "--zip", path}
				var out, stderr bytes.Buffer
				done := make(chan int, 1)
				go func() { done <- Run(ctxRun, "test", append(args, extra...), nil, &out, &stderr) }()
				select {
				case <-ctx.Done():
					t.Fatal("report or driver cleanup did not finish")
				case code := <-done:
					if code != want || (code != 0 && out.Len() != 0) || (code == 0 && stderr.Len() != 0) ||
						strings.Contains(out.String()+stderr.String(), "private_value") {
						t.Fatal("unexpected delivery status, receipt or private data", code)
					}
				}
				if want != 0 {
					return stderr.String()
				}
				return out.String()
			}
			checkFiles := func(count int) {
				t.Helper()
				files, err := os.ReadDir(dir)
				if err != nil || len(files) != count || recoveryFile(t, "previous.zip") != "keep" {
					t.Fatal("unexpected staging files or changed previous delivery")
				}
				checkReportFilesClosed(t, dir)
			}

			msg := deliver(first, "interrupted.zip", 1)
			checkErrorCode(t, msg, tc.code, tc.action)
			checkFiles(1)
			plan := readReportPlan(t, deliver(ctx, "retry.zip", 0, "--dry-run"))
			if source.Queries() != 1 || plan.Destination != "zip" || plan.MaskCount != 1 ||
				!slices.Equal(plan.Formats, []string{"csv", "html"}) || !slices.Contains(plan.Deferred, "required_mask_positions") {
				t.Fatal("unexpected read or changed retry plan")
			}
			checkFiles(1)
			receipt, files := readDeliveredZIP(t, deliver(ctx, "retry.zip", 0))
			if source.Queries() != 2 || receipt.ZIP != "retry.zip" || receipt.RowCount != 257 ||
				!slices.Equal(receipt.Metadata.MaskedColumns, []int{0}) || len(receipt.Files) != 2 {
				t.Fatal("expected one fresh, complete masked delivery")
			}
			for _, name := range []string{"report.csv", "report.html"} {
				if strings.Count(files[name], "[REDACTED]") != 257 || strings.Contains(files[name], "private_value") {
					t.Fatal("missing or unmasked rows in", name)
				}
			}
			checkFiles(2)
		})
	}
}
