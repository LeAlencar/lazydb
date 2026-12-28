//go:build linux || darwin

package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/mcpserver"
)

func TestMCPReceiptSQLApproval(t *testing.T) {
	isolatedCLI(t)
	t.Setenv("SQL_EXPORT_DEMO", db.DemoDSN)
	run(t, "", 0, "connections", "add", "reader", "--env", "SQL_EXPORT_DEMO")
	output := grantOutputDir(t)
	g := sqlExportGrant(t, output, "5m", "65536")
	dir, inbox := approvalInbox(t)
	s, _ := approvalSession(t, dir, "--grant", g.ID)
	id := fmt.Sprintf("%d-75a65657cd2c46968c7578b42128af87", time.Now().Unix())
	const sql = "SELECT id,'private_cell' AS private_label FROM orders ORDER BY id"
	request := map[string]any{"sql": sql, "request_id": id}
	done := beginReview(t.Context(), s, "propose_export", request)
	original := approvalEvent(t, inbox, false)
	if !strings.Contains(original.Scope, "new export "+id) || original.SQL != sql {
		t.Fatal("missing operation in approval")
	}
	original.Decide(true)
	approvalEvent(t, inbox, true)
	got := finishReview(t, done, true)
	// Recovery needs a fresh decision but no provider lookup or database.
	t.Setenv("SQL_EXPORT_DEMO", "private_invalid")
	restarted, _ := approvalSession(t, dir, "--grant", g.ID)
	request["recover_only"] = true
	for _, approve := range []bool{false, true} {
		done := beginReview(t.Context(), restarted, "propose_export", request)
		review := approvalEvent(t, inbox, false)
		if !strings.Contains(review.Scope, "recover receipt only "+id) || review.Nonce == original.Nonce || review.SQL != sql {
			t.Fatal("recovery reused approval or hid inputs")
		}
		review.Decide(approve)
		approvalEvent(t, inbox, true)
		if result := finishReview(t, done, approve); approve && result != got {
			t.Fatal("receipt changed")
		}
	}
	request["sql"] = sql + " LIMIT 1"
	finishReview(t, beginReview(t.Context(), restarted, "propose_export", request), false)
	request["sql"] = sql
	run(t, "", 0, "grants", "revoke", g.ID)
	finishReview(t, beginReview(t.Context(), restarted, "propose_export", request), false)
	if files, err := os.ReadDir(output); err != nil || len(files) != 2 {
		t.Fatal("recovery changed files")
	}
	// The operator's offline lookup outlives the grant and is independent
	// of the CLI report history, saved profiles and destination files.
	path, _ := config.Path()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(output, output+".moved"); err != nil {
		t.Fatal(err)
	}
	out, _ := run(t, "", 0, "mcp", "receipt", id, "--json")
	checkHelpSchema(t, readCommandHelp(t, "mcp receipt").Forms[0].Result, out, true)
	var outcome mcpserver.ExportOutcome
	if json.Unmarshal([]byte(out), &outcome) != nil || outcome.Status != "completed" || outcome.Tool != "propose_export" || outcome.Receipt == nil || len(outcome.Receipt.Files) != 2 || !strings.Contains(got, outcome.Receipt.Files[0]) {
		t.Fatal(out)
	}
	if table, _ := run(t, "", 0, "mcp", "receipt", id, "--format", "table"); !strings.Contains(table, outcome.Receipt.Files[1]) || !strings.Contains(table, "incomplete") {
		t.Fatal(table)
	}
	if history, _ := run(t, "", 0, "receipts", "list", "--json"); strings.Contains(history, outcome.FileID) {
		t.Fatal("wrote to CLI history")
	}
	raw, err := os.ReadFile(filepath.Join(filepath.Dir(path), "mcp-exports", "requests.db"))
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"private_", "SELECT", g.ID, output, "SQL_EXPORT_DEMO", "review-42"} {
		if strings.Contains(out, secret) || bytes.Contains(raw, []byte(secret)) {
			t.Fatal("export store contains private data")
		}
	}
}

func TestMCPReceiptReportReviewCannotBeBypassed(t *testing.T) {
	reportMaskProfiles(t)
	saveReportSQL(t, "orders", "SELECT 'private_cell' AS email, 2 AS secret")
	dst := grantOutputDir(t)
	out, _ := run(t, "", 0, "grants", "create", "--conn", "reader", "--task", "review-42", "--ttl", "5m", "--report", "orders", "--output-dir", dst, "--output-format", "csv", "--mask", "secret", "--json")
	var created struct{ Grant mcpserver.Grant }
	if json.Unmarshal([]byte(out), &created) != nil {
		t.Fatal("grant")
	}
	dir, inbox := approvalInbox(t)
	s, _ := approvalSession(t, dir, "--grant", created.Grant.ID)
	id := fmt.Sprintf("%d-57ac247ba82860aec7e591bfe221db43", time.Now().Unix())
	request := map[string]any{"name": "orders", "request_id": id}
	done := beginReview(t.Context(), s, "run_report", request)
	approvalEvent(t, inbox, false).Decide(false)
	approvalEvent(t, inbox, true)
	finishReview(t, done, false)
	state, _ := run(t, "", 0, "mcp", "receipt", id, "--json")
	if !strings.Contains(state, `"status":"failed"`) {
		t.Fatal(state)
	}
	noSQLExportFiles(t, dst)
	finishReview(t, beginReview(t.Context(), s, "run_report", request), false)
	// A new, explicitly approved call can proceed after confirmed cleanup.
	id = fmt.Sprintf("%d-57ac247ba82860aec7e591bfe221db44", time.Now().Unix())
	request["request_id"] = id
	done = beginReview(t.Context(), s, "run_report", request)
	approvalEvent(t, inbox, false).Decide(true)
	approvalEvent(t, inbox, true)
	finishReview(t, done, true)
	request["recover_only"] = true
	unreviewed := liveGrantCLI(t, created.Grant.ID)
	finishReview(t, beginReview(t.Context(), unreviewed, "run_report", request), false)
	sqlGrant := sqlExportGrant(t, dst, "5m", "65536")
	sqlSession, _ := approvalSession(t, dir, "--grant", sqlGrant.ID)
	finishReview(t, beginReview(t.Context(), sqlSession, "propose_export", map[string]any{
		"sql": "SELECT 1 AS private_label", "request_id": id,
	}), false)
	done = beginReview(t.Context(), s, "run_report", request)
	r := approvalEvent(t, inbox, false)
	run(t, "", 0, "grants", "revoke", created.Grant.ID)
	r.Decide(true)
	approvalEvent(t, inbox, true)
	finishReview(t, done, false)
	if files, err := os.ReadDir(dst); err != nil || len(files) != 1 {
		t.Fatal("denial removed original file")
	}
}
