package mcpserver

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/export"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func newExportID(t *testing.T) string {
	t.Helper()
	var nonce [16]byte
	rand.Read(nonce[:])
	return fmt.Sprintf("%d-%x", time.Now().Unix(), nonce)
}

func exportState(t *testing.T, id, status string) ExportOutcome {
	t.Helper()
	outcome, err := LookupExport(t.Context(), id)
	if err != nil || outcome.Status != status || (outcome.Receipt != nil) != (status == "completed") {
		t.Fatalf("expected %s, got %+v, %v", status, outcome, err)
	}
	return outcome
}

func exportDatabasePath(t *testing.T) string {
	t.Helper()
	path, err := config.Path()
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(filepath.Dir(path), "mcp-exports", "requests.db")
}

// Terminate the actual stdio session on its first receipt write, before a
// single byte of the response reaches the client.
type lostExportReply struct {
	io.Writer
	disconnect context.CancelFunc
}

func (w lostExportReply) Write(b []byte) (int, error) {
	if bytes.Contains(b, []byte(`"structuredContent"`)) {
		w.disconnect()
		return 0, io.ErrClosedPipe
	}
	return w.Writer.Write(b)
}

func TestMCPExportRecoveryAcrossSessions(t *testing.T) {
	_, dir := reportFixtures(t, "SELECT lazydb_test_step({{key:text}}) AS secret, 1 AS customer_id, {{value:text}} AS label")
	g := reportGrant(t, dir, 65536, "csv")
	id := newExportID(t)
	step := make(chan struct{})
	release := make(chan struct{})
	resume := sync.OnceFunc(func() { close(release) })
	var calls atomic.Int32
	reportSteps.Store(t.Name(), func() error {
		if calls.Add(1) == 1 {
			close(step)
			<-release
		}
		return nil
	})
	defer reportSteps.Delete(t.Name())
	p, err := LoadGrant(t.Context(), g.ID)
	if err != nil {
		t.Fatal(err)
	}
	pool := demo(t)
	first, _ := connectStdio(t, t.Context(), func(ctx context.Context, in io.Reader, out io.Writer) error {
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		return Serve(ctx, pool, "test", time.Second*5, in, lostExportReply{out, cancel}, p)
	})
	other := reportSession(t, g)
	defer resume()
	in := args{"name": "orders", "params": []string{"key=" + t.Name(), "value=private_value"}, "request_id": id}
	done := make(chan error, 1)
	// Drop the original response. The restarted caller has only its inputs.
	go func() {
		_, err := first.CallTool(t.Context(), &mcp.CallToolParams{Name: "run_report", Arguments: in})
		done <- err
	}()
	select {
	case <-step:
	case err := <-done:
		t.Fatalf("export did not reach SQLite: %v", err)
	case <-time.After(2 * time.Second):
		t.Fatal("export never started")
	}
	progress := exportState(t, id, "in_progress")
	r := checkToolError(t, other, "run_report", in, "operation_failed", "stop")
	checkToolRecovery(t, r, "recover_receipt")
	if msg := r.Content[0].(*mcp.TextContent).Text; !strings.Contains(msg, "in progress") {
		t.Fatal(msg)
	}
	resume()
	if err := <-done; err == nil {
		t.Fatal("client unexpectedly got the first response")
	}
	completed := exportState(t, id, "completed")
	if completed.FileID != progress.FileID || completed.Receipt.Files[0] != progress.FileID+".csv" {
		t.Fatal("lost the reserved file ID")
	}
	restarted := reportSession(t, g)
	got := call(t, restarted, "run_report", in, false)
	in["recover_only"] = true
	if next := call(t, other, "run_report", in, false); got != next || !strings.Contains(got, completed.Receipt.Files[0]) || strings.Contains(got, "private_value") {
		t.Fatal("did not recover the same sanitized receipt")
	}
	in["params"] = []string{"key=" + t.Name(), "value=other"}
	denied := checkToolError(t, other, "run_report", in, "permission_denied", "check_permissions")
	checkToolRecovery(t, denied, "check_permissions")
	in["params"] = []string{"key=" + t.Name(), "value=private_value"}
	another := reportGrant(t, dir, 65536, "csv")
	checkToolError(t, reportSession(t, another), "run_report", in, "permission_denied", "check_permissions")
	if _, err := RevokeGrant(g.ID); err != nil {
		t.Fatal(err)
	}
	checkToolError(t, restarted, "run_report", in, "permission_denied", "check_permissions")
	exportState(t, id, "completed")
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 1 || calls.Load() != 1 {
		t.Fatal("duplicate ran SQL or changed output")
	}
	raw, err := os.ReadFile(exportDatabasePath(t))
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"private_value", t.Name(), "SELECT", dir, g.ID, "REPORT_GRANT_DEMO", "customer_id"} {
		if bytes.Contains(raw, []byte(secret)) {
			t.Fatal("stored private input or grant settings")
		}
	}
}

func TestMCPExportRecoveryValidation(t *testing.T) {
	_, dir := reportFixtures(t, "SELECT 1 AS secret, 2 AS customer_id")
	s := reportSession(t, reportGrant(t, dir, 65536, "csv"))
	id := newExportID(t)
	for _, in := range []args{
		{"request_id": ""}, {"request_id": "../private_value"}, {"request_id": id + "0"},
		{"request_id": nil}, {"recover_only": true}, {"request_id": id, "recover_only": false},
	} {
		in["name"] = "orders"
		checkToolError(t, s, "run_report", in, "invalid_input", "correct_input")
	}
	for _, in := range []args{
		{"request_id": id, "recover_only": true},
		{"request_id": fmt.Sprint(time.Now().Add(-25*time.Hour).Unix()) + id[10:]},
		{"request_id": fmt.Sprint(time.Now().Add(time.Hour).Unix()) + id[10:]},
	} {
		in["name"] = "orders"
		r := checkToolError(t, s, "run_report", in, "operation_failed", "stop")
		checkToolRecovery(t, r, "inspect_outputs")
	}
	exportState(t, id, "unknown")
	assertEmpty(t, dir)
	call(t, s, "run_report", args{"name": "orders"}, false)
	if _, err := os.Stat(exportDatabasePath(t)); !os.IsNotExist(err) {
		t.Fatal("legacy exports or lookups initialized storage")
	}
}

func TestMCPExportRecoveryCleanup(t *testing.T) {
	for _, mode := range []string{"byte limit", "mask", "revoked", "replaced", "commit failure"} {
		t.Run(mode, func(t *testing.T) {
			query := "SELECT lazydb_test_step({{key:text}}) AS secret, 1 AS customer_id"
			if mode == "mask" {
				query = strings.Replace(query, "secret", "other", 1)
			}
			_, dir := reportFixtures(t, query)
			budget := int64(65536)
			if mode == "byte limit" {
				budget = 100 // The file fits, the SDK receipt does not.
			}
			g := reportGrant(t, dir, budget, "csv")
			s := reportSession(t, g)
			id := newExportID(t)
			var calls atomic.Int32
			reportSteps.Store(t.Name(), func() error {
				calls.Add(1)
				switch mode {
				case "revoked":
					_, err := RevokeGrant(g.ID)
					return err
				case "replaced":
					files, err := os.ReadDir(dir)
					if err != nil || len(files) != 1 {
						return fmt.Errorf("missing reserved file")
					}
					path := filepath.Join(dir, files[0].Name())
					if err := os.Rename(path, path+".moved"); err != nil {
						return err
					}
					if err := os.WriteFile(path, []byte("keep"), 0600); err != nil {
						return err
					}
					return fmt.Errorf("interrupted export")
				case "commit failure":
					db, err := exportDB(true)
					if err != nil {
						return err
					}
					defer db.Close()
					_, err = db.Exec(`CREATE TRIGGER interrupt BEFORE UPDATE ON requests
						WHEN instr(CAST(NEW.data AS TEXT),'"completed"') > 0
						BEGIN SELECT RAISE(ABORT,'private_value'); END`)
					return err
				}
				return nil
			})
			defer reportSteps.Delete(t.Name())
			in := args{"name": "orders", "params": []string{"key=" + t.Name()}, "request_id": id}
			if mode == "commit failure" {
				r := checkToolError(t, s, "run_report", in, "operation_failed", "stop")
				checkToolRecovery(t, r, "recover_receipt")
			} else {
				call(t, s, "run_report", in, true)
			}
			want := "failed"
			if mode == "replaced" || mode == "commit failure" {
				want = "indeterminate"
			}
			state := exportState(t, id, want)
			call(t, s, "run_report", in, true)
			if want == "indeterminate" {
				in["recover_only"] = true
				r := checkToolError(t, s, "run_report", in, "operation_failed", "stop")
				checkToolRecovery(t, r, "inspect_outputs")
			}
			if calls.Load() != 1 {
				t.Fatal("failed or indeterminate export executed again")
			}
			if want == "failed" {
				assertEmpty(t, dir)
			} else {
				data, err := os.ReadFile(filepath.Join(dir, state.FileID+".csv"))
				if err != nil || mode == "replaced" && string(data) != "keep" || mode == "commit failure" && !bytes.Contains(data, []byte("[REDACTED]")) {
					t.Fatal("uncertain or replaced output was lost")
				}
			}
		})
	}
}

func TestMCPExportRecoveryFixedPolicy(t *testing.T) {
	_, dir := reportFixtures(t, "SELECT 1 AS secret, 2 AS customer_id")
	saveReportProfile(t, reportProfile)
	path := writePolicy(t, reportsPolicy(dir))
	start := func() *mcp.ClientSession {
		p, err := LoadPolicy(path)
		if err != nil {
			t.Fatal(err)
		}
		c, ok := grantProfile(p.profile)
		bound, err := p.WithProfile(c)
		if !ok || err != nil {
			t.Fatal("missing profile")
		}
		s, _ := connectPolicy(t, demo(t), 5*time.Second, bound)
		return s
	}
	in := args{"name": "orders", "request_id": newExportID(t)}
	s := start()
	receipt := call(t, s, "run_report", in, false)
	in["recover_only"] = true
	if call(t, start(), "run_report", in, false) != receipt || !strings.Contains(receipt, `"masked_columns":[0,1]`) {
		t.Fatal("recovery lost the required masks")
	}
	saveReportProfile(t, `{"name":"reader","env":"REPORT_GRANT_DEMO"}`)
	checkToolError(t, s, "run_report", in, "permission_denied", "check_permissions")
	checkToolError(t, start(), "run_report", in, "permission_denied", "check_permissions")
}

func TestMCPExportRecoveryDiscovery(t *testing.T) {
	src, east := reportFixtures(t, "SELECT source,secret FROM orders")
	west := filepath.Join(t.TempDir(), "west")
	if err := os.Mkdir(west, 0700); err != nil {
		t.Fatal(err)
	}
	cfg := discoveryDatabases(t)
	body := discoveryReport("east", "private_value_A", east, 2) + discoveryReport("west", "private_value_B", west, 2)
	path := writePolicy(t, body)
	start := func() *mcp.ClientSession {
		d, err := LoadDiscovery(path)
		if err != nil {
			t.Fatal(err)
		}
		s, _ := connectStdio(t, t.Context(), func(ctx context.Context, in io.Reader, out io.Writer) error {
			return d.Serve(ctx, "test", time.Second, in, out)
		})
		return s
	}
	s := start()
	id := newExportID(t)
	in := args{"name": "orders", "connection": "east", "request_id": id}
	got := call(t, s, "run_report", in, false)
	in["recover_only"] = true
	if call(t, start(), "run_report", in, false) != got {
		t.Fatal("wrong receipt")
	}
	in["connection"] = "west"
	checkToolError(t, s, "run_report", in, "permission_denied", "check_permissions")
	assertEmpty(t, west)
	in["connection"] = "east"
	cfg.Connections[0].Production = true
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	checkToolError(t, s, "run_report", in, "permission_denied", "check_permissions")
	cfg.Connections[0].Production = false
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.Replace(body, "max_rows = 2", "max_rows = 1", 1)), 0600); err != nil {
		t.Fatal(err)
	}
	checkToolError(t, s, "run_report", in, "permission_denied", "check_permissions")
	checkToolError(t, start(), "run_report", in, "permission_denied", "check_permissions")
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "orders.sql"), []byte("SELECT 42 AS secret"), 0600); err != nil {
		t.Fatal(err)
	}
	checkToolError(t, s, "run_report", in, "permission_denied", "check_permissions")
	checkToolError(t, start(), "run_report", in, "permission_denied", "check_permissions")
}

func TestMCPExportRecoveryStoreBoundaries(t *testing.T) {
	_, dir := reportFixtures(t, "SELECT 1 AS secret, 1 AS customer_id")
	g := reportGrant(t, dir, 65536, "csv")
	p, err := LoadGrant(t.Context(), g.ID)
	if err != nil {
		t.Fatal(err)
	}
	service, err := p.loadReports()
	if err != nil {
		t.Fatal(err)
	}
	defer service.close()
	s := reportSession(t, g)
	id := newExportID(t)
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	var callState exportCall
	ctx = context.WithValue(ctx, exportCallKey{}, &callState)
	arg := runReportArgs{reportName: reportName{"orders"}, exportRequest: exportRequest{RequestID: id}}
	if err := prepareExport(ctx, nil, tools{policy: p, reports: service}, "run_report", arg); err != nil {
		t.Fatal(err)
	}
	// Simulate death after file creation but before the middleware committed.
	file := filepath.Join(dir, callState.record.FileID+".csv")
	if err := os.WriteFile(file, []byte("partial"), 0600); err != nil {
		t.Fatal(err)
	}
	db, err := exportDB(true)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	record := callState.record
	record.Deadline = time.Now().Add(-time.Second).UTC()
	raw, _ := json.Marshal(record)
	if _, err := db.Exec("UPDATE requests SET data=? WHERE id=?", raw, id); err != nil {
		t.Fatal(err)
	}
	exportState(t, id, "indeterminate")
	checkToolError(t, s, "run_report", args{"name": "orders", "request_id": id}, "operation_failed", "stop")
	if data, err := os.ReadFile(file); err != nil || string(data) != "partial" {
		t.Fatal("changed interrupted files")
	}
	// Fill the remaining slots without doing hundreds of real exports.
	if _, err := db.Exec(`WITH RECURSIVE slots(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM slots WHERE i < ?)
		INSERT INTO requests SELECT printf('%s-%032x',?,i),? FROM slots`, exportCapacity-1, id[:10], raw); err != nil {
		t.Fatal(err)
	}
	fresh := newExportID(t)
	checkToolError(t, s, "run_report", args{"name": "orders", "request_id": fresh}, "operation_failed", "stop")
	exportState(t, id, "indeterminate")
	exportState(t, fresh, "unknown")
	expired := fmt.Sprint(time.Now().Add(-25*time.Hour).Unix()) + id[10:]
	if _, err := db.Exec("UPDATE requests SET id=? WHERE id=?", expired, id[:10]+"-"+fmt.Sprintf("%032x", 1)); err != nil {
		t.Fatal(err)
	}
	call(t, s, "run_report", args{"name": "orders", "request_id": fresh}, false)
	exportState(t, fresh, "completed")
	exportState(t, expired, "expired")
	checkToolError(t, s, "run_report", args{"name": "orders", "request_id": expired}, "operation_failed", "stop")
	var count int
	if err := db.QueryRow("SELECT count(*) FROM requests").Scan(&count); err != nil || count != exportCapacity {
		t.Fatal("unbounded store")
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(exportDatabasePath(t), 0644); err != nil {
			t.Fatal(err)
		}
		if _, err := LookupExport(t.Context(), fresh); err == nil {
			t.Fatal("shared store was accepted")
		}
		checkToolError(t, s, "run_report", args{"name": "orders", "request_id": fresh}, "operation_failed", "stop")
	}
}

func TestMCPExportReceiptSanitization(t *testing.T) {
	id := rand.Text()
	r := exportRecord{ExportOutcome: ExportOutcome{Tool: "run_report", FileID: id, Status: "completed", ExpiresAt: time.Now(),
		Receipt: &export.Summary{Files: []string{id + ".csv"}, Metadata: &export.Metadata{Scope: "query_result", Completeness: "complete", MaskedColumns: []int{0}, Limit: 1, MaxBytes: 1000}}},
		Deadline: time.Now(), Binding: strings.Repeat("a", 64)}
	if !r.valid() {
		t.Fatal("invalid test receipt")
	}
	for _, bad := range []string{"../private_value", "/private_value.csv", id + ".csv/private_value", "wrong.csv"} {
		r.Receipt.Files[0] = bad
		if r.valid() {
			t.Fatal("accepted unsafe file name")
		}
	}
	r.Receipt.Files[0] = id + ".csv"
	r.Receipt.Manifest = "/private_value"
	if r.valid() {
		t.Fatal("accepted a manifest path")
	}
}

func TestExportRecoverySharesTaskBudget(t *testing.T) {
	_, dir := reportFixtures(t, "SELECT 'private_value' AS secret, customer_id FROM orders")
	g := budgetReportGrant(t, dir, GrantBudget{Calls: 3, Rows: 3, Bytes: 65536, Exports: 2})
	in := args{"name": "orders", "request_id": newExportID(t)}
	first := call(t, reportSession(t, g), "run_report", in, false)
	after := budgetRemaining(t, g)
	if *after.Exports != 1 || *after.Rows != 1 {
		t.Fatal("first export did not charge its own rows and file")
	}
	// The replay returns two original rows in the summary, even though
	// there is only enough budget left to produce one new row.
	if got := call(t, reportSession(t, g), "run_report", in, false); got != first {
		t.Fatal("replay changed the receipt")
	}
	left := budgetRemaining(t, g)
	if *left.Exports != 1 || *left.Rows != 1 || *left.Calls != 1 || *left.Bytes != *after.Bytes-int64(len(first)) {
		t.Fatal("receipt replay should only spend a call and the receipt bytes")
	}
	g = budgetReportGrant(t, dir, GrantBudget{Calls: 2, Rows: 1, Exports: 1})
	in["request_id"] = newExportID(t)
	first = call(t, reportSession(t, g), "run_report", in, false)
	in["recover_only"] = true
	if got := call(t, reportSession(t, g), "run_report", in, false); got != first {
		t.Fatal("explicit receipt recovery failed after last export")
	}
	budgetDenial(t, reportSession(t, g), "run_report", in, "calls_exhausted")
}

func TestExportRecoveryRequiresSuccessfulAccounting(t *testing.T) {
	_, dir := reportFixtures(t, "SELECT lazydb_test_step({{key:text}}) AS secret, 1 AS customer_id")
	g := budgetReportGrant(t, dir, GrantBudget{Exports: 1})
	path := filepath.Join(filepath.Dir(grantPath(t, g.ID)), g.account().name)
	reportSteps.Store(t.Name(), func() error { return os.Remove(path) })
	defer reportSteps.Delete(t.Name())
	id := newExportID(t)
	in := args{"name": "orders", "request_id": id, "params": []string{"key=" + t.Name()}}
	budgetDenial(t, reportSession(t, g), "run_report", in, "accounting_unavailable")
	assertEmpty(t, dir)
	exportState(t, id, "failed")
}
