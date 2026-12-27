package export

import (
	"strings"
	"testing"

	"github.com/lealencar/lazydb/internal/db"
)

func TestBoundedDisplayBudget(t *testing.T) {
	ctx := t.Context()
	pool, err := db.Open(ctx, db.DemoDSN, true)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	for _, limit := range []int{0, 501} {
		if _, err := ReadBounded(ctx, pool, "SELECT 1", limit, Mask{}); err == nil {
			t.Fatal("invalid display limit", limit)
		}
	}
	// More than four MiB across several stream batches.
	const sql = "SELECT printf('%0800000d',id) AS large FROM orders ORDER BY id"
	if _, err := ReadBounded(ctx, pool, sql, 7, Mask{}); err == nil || !strings.Contains(err.Error(), "4 MiB") {
		t.Fatal("display budget", err)
	}
	mask, err := ParseMask([]string{"large"})
	if err != nil {
		t.Fatal(err)
	}
	r, err := ReadBounded(ctx, pool, sql, 7, mask)
	if err != nil || len(r.Rows) != 7 || r.Rows[6][0] != redacted || r.Truncated {
		t.Fatal("bounded masked data", err)
	}
}
