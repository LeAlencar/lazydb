//go:build linux || darwin

package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/export"
	"github.com/lealencar/lazydb/internal/mcpserver"
)

func TestGrantBudgetSQLReview(t *testing.T) {
	isolatedCLI(t)
	t.Setenv("GRANT_DEMO", db.DemoDSN)
	run(t, "", 0, "connections", "add", "reader", "--env", "GRANT_DEMO")
	output := grantOutputDir(t)
	raw, _ := run(t, "", 0, "grants", "create", "--conn", "reader", "--task", "review", "--ttl", "1m",
		"--tool", "propose_export", "--allow-sql", "--output-dir", output, "--output-format", "csv",
		"--output-format", "html", "--mask", "customer_id", "--limit", "10", "--max-bytes", "65536",
		"--total-calls", "4", "--total-rows", "2", "--total-bytes", "32768", "--total-exports", "1")
	var receipt struct{ Grant mcpserver.Grant }
	if err := json.Unmarshal([]byte(raw), &receipt); err != nil {
		t.Fatal(err)
	}
	dir, inbox := approvalInbox(t)
	s, _ := approvalSession(t, dir, "--grant", receipt.Grant.ID)
	other, _ := approvalSession(t, dir, "--grant", receipt.Grant.ID)
	request := map[string]any{"sql": "SELECT id, customer_id FROM orders ORDER BY id"}
	deny := func() {
		t.Helper()
		select {
		case res := <-beginReview(t.Context(), other, "propose_export", request):
			if res.err != nil || !res.r.IsError || res.r.Meta["error"].(map[string]any)["reason"] != "exports_exhausted" {
				t.Fatal("expected export denial")
			}
		case <-inbox.Events:
			t.Fatal("depleted call reached the operator")
		case <-time.After(3 * time.Second):
			t.Fatal("missing budget denial")
		}
	}
	var cost int64
	for _, approve := range []bool{false, true} {
		done := beginReview(t.Context(), s, "propose_export", request)
		r := approvalEvent(t, inbox, false)
		if r.Rows != 2 || r.CombinedBytes != 32768 || r.FileBytes != 32768 || r.ResultBytes != 32768 {
			t.Fatal("operator did not see reserved bounds")
		}
		deny()
		noSQLExportFiles(t, output)
		r.Decide(approve)
		approvalEvent(t, inbox, true)
		text := finishReview(t, done, approve)
		if approve {
			var summary export.Summary
			if json.Unmarshal([]byte(text), &summary) != nil || summary.RowCount != 2 || len(summary.Files) != 2 {
				t.Fatal("invalid export receipt")
			}
			cost = int64(len(text))
			for _, file := range summary.Files {
				info, err := os.Stat(filepath.Join(output, file))
				if err != nil {
					t.Fatal(err)
				}
				cost += info.Size()
			}
		}
	}
	deny()
	list, err := mcpserver.ListGrants()
	if err != nil || len(list) != 1 {
		t.Fatal("missing grant")
	}
	left := list[0].Remaining
	if *left.Calls != 2 || *left.Exports != 0 || *left.Rows != 0 || *left.Bytes != 32768-cost {
		t.Fatal("review denial or multi-format export charged incorrectly")
	}
}
