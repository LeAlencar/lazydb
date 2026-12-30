package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/export"
	"github.com/lealencar/lazydb/internal/testutil/reportpg"
)

func TestReportConnectionLoss(t *testing.T) {
	_, dir := reportFixtures(t, "SELECT secret FROM orders")
	// The connection fails at the row limit, before the lookahead can
	// distinguish an exact result from a truncated one.
	p := loadPolicy(t, strings.Replace(reportsPolicy(dir), "max_rows=2", "max_rows=257", 1))
	source := reportpg.Start(t, func(query int32) reportpg.End {
		switch query {
		case 1:
			return reportpg.Fatal
		case 2:
			return reportpg.Disconnect
		}
		return reportpg.Complete
	})

	// A leaked transaction or pool slot would block the second request.
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	pool, err := db.Open(ctx, source.DSN, true)
	if err != nil {
		t.Fatal("could not open the report fixture")
	}
	t.Cleanup(pool.Close)
	s, _ := connectPolicy(t, pool, 5*time.Second, p)
	in := args{"name": "orders"}
	checkToolError(t, s, "run_report", in, "connection_failed", "reconnect")
	assertEmpty(t, dir)
	// Without a typed server error, don't guess at a retry action.
	checkToolError(t, s, "run_report", in, "operation_failed", "stop")
	assertEmpty(t, dir)

	var receipt export.Summary
	raw := call(t, s, "run_report", in, false)
	if json.Unmarshal([]byte(raw), &receipt) != nil || receipt.RowCount != 257 || receipt.Truncated ||
		len(receipt.Files) != 3 || source.Queries() != 3 || strings.Contains(raw, "private_value") {
		t.Fatal("expected a fresh receipt after reconnection")
	}
	data, err := os.ReadFile(filepath.Join(dir, receipt.Files[0]))
	if err != nil || bytes.Count(data, []byte("[REDACTED]")) != 257 || bytes.Contains(data, []byte("private_value")) {
		t.Fatal("missing or unmasked rows after reconnection")
	}
}
