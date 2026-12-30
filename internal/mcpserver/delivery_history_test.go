package mcpserver

import (
	"context"
	"io"
	"testing"
	"time"

	"github.com/lealencar/lazydb/internal/receipts"
)

func TestDeliveryHistoryRevokedDuringExport(t *testing.T) {
	_, dir := reportFixtures(t, "SELECT lazydb_test_step({{key:text}}) AS secret, 1 AS customer_id")
	g := reportGrant(t, dir, 65536, "csv")
	p, err := LoadGrant(t.Context(), g.ID)
	if err != nil {
		t.Fatal(err)
	}
	pool := demo(t)
	s, _ := connectStdio(t, t.Context(), func(ctx context.Context, in io.Reader, out io.Writer) error {
		ctx = WithReportHistory(ctx, 10, func() { t.Error("attempted history write") })
		return Serve(ctx, pool, "test", 5*time.Second, in, out, p)
	})
	reportSteps.Store(t.Name(), func() error { _, err := RevokeGrant(g.ID); return err })
	defer reportSteps.Delete(t.Name())
	checkToolError(t, s, "run_report", args{"name": "orders", "params": []string{"key=" + t.Name()}}, "permission_denied", "check_permissions")
	assertEmpty(t, dir)
	if entries, err := receipts.ForTarget(t.Context(), "reader", false); err != nil || len(entries) != 0 {
		t.Fatal(entries, err)
	}
}
