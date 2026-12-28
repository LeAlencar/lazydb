//go:build linux || darwin

package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lealencar/lazydb/internal/activity"
	"github.com/lealencar/lazydb/internal/approval"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/export"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func approvalInbox(t *testing.T) (string, *approval.Inbox) {
	t.Helper()
	dir, err := os.MkdirTemp("", "ldb-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	inbox, err := approval.Listen(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(inbox.Close)
	return dir, inbox
}

func approvalEvent(t *testing.T, inbox *approval.Inbox, removed bool) *approval.Request {
	t.Helper()
	select {
	case e, ok := <-inbox.Events:
		if !ok || e.Removed != removed {
			t.Fatal("unexpected review event")
		}
		return e.Request
	case <-time.After(4 * time.Second):
		t.Fatal("missing review event")
	}
	return nil
}

// The CLI owns a real stdio server. Keep stdout exclusively for the SDK,
// including when the remote client withdraws a call or closes stdin.
func approvalSession(t *testing.T, dir string, flags ...string) (*mcp.ClientSession, io.Closer) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	stdin, send := io.Pipe()
	recv, stdout := io.Pipe()
	var stderr bytes.Buffer
	done := make(chan int, 1)
	go func() {
		code := Run(ctx, "test", append([]string{"mcp", "--require-approval", dir}, flags...), stdin, stdout, &stderr)
		stdout.Close()
		done <- code
	}()
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	s, err := client.Connect(ctx, &mcp.IOTransport{Reader: recv, Writer: send}, nil)
	t.Cleanup(func() {
		defer cancel()
		send.Close()
		if s != nil {
			defer s.Close()
		}
		select {
		case code := <-done:
			if code != 0 || stderr.Len() != 0 {
				t.Errorf("stdio exit %d or unexpected stderr", code)
			}
		case <-time.After(3 * time.Second):
			t.Error("stdio server did not stop")
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	return s, send
}

type reviewResult struct {
	r   *mcp.CallToolResult
	err error
}

func beginReview(ctx context.Context, s *mcp.ClientSession, name string, args map[string]any) <-chan reviewResult {
	done := make(chan reviewResult, 1)
	go func() {
		r, err := s.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		done <- reviewResult{r, err}
	}()
	return done
}

func finishReview(t *testing.T, done <-chan reviewResult, success bool) string {
	t.Helper()
	select {
	case result := <-done:
		r := result.r
		if result.err != nil || r == nil || r.IsError == success || len(r.Content) != 1 {
			t.Fatalf("unexpected MCP outcome, want success %v, transport error %v", success, result.err)
		}
		text := r.Content[0].(*mcp.TextContent).Text
		raw, _ := json.Marshal(r.StructuredContent)
		if strings.Contains(text, "private_") || strings.Contains(text, "SELECT ") || success && string(raw) != text || !success && r.StructuredContent != nil {
			t.Fatal("unsafe or inconsistent MCP result")
		}
		return text
	case <-time.After(4 * time.Second):
		t.Fatal("missing tool response")
	}
	return ""
}

func TestApprovalFlags(t *testing.T) {
	isolatedCLI(t)
	for _, args := range [][]string{
		{"approvals", "private_dir"}, {"approvals", "private_dir", "--json"}, {"mcp", "--require-approval", "private_dir"},
		{"mcp", "--demo", "--require-approval", ""}, {"mcp", "--demo", "--require-approval", "private_dir", "--require-approval", "private_other"},
		{"mcp", "--dsn", "private_dsn", "--require-approval", "private_dir"}, {"ping", "--require-approval", "private_dir"},
		{"mcp", "--grant", "private_grant", "--demo", "--require-approval", "private_dir"},
	} {
		if _, msg := run(t, "", 2, args...); strings.Contains(msg, "private_") {
			t.Fatal("leaked a flag")
		}
	}
	if readCommandHelp(t, "mcp").Forms[0].Flags["require-approval"] == nil || len(readCommandHelp(t, "approvals").Forms[0].Flags) != 0 {
		t.Fatal("incorrect approval discovery")
	}
}

func TestApprovalConcurrentQuery(t *testing.T) {
	isolatedCLI(t)
	dir, inbox := approvalInbox(t)
	s, _ := approvalSession(t, dir, "--demo")
	list, err := s.ListTools(t.Context(), nil)
	if err != nil || len(list.Tools) != 7 {
		t.Fatal("changed MCP tool set")
	}
	if !strings.Contains(finishReview(t, beginReview(t.Context(), s, "ping", map[string]any{}), true), "sqlite") {
		t.Fatal("metadata affected")
	}
	for _, a := range []map[string]any{{"sql": "DELETE FROM orders"}, {"sql": "SELECT 1", "approve": true}, {"sql": "SELECT 1", "limit": 201}} {
		finishReview(t, beginReview(t.Context(), s, "query", a), false)
	}
	query := func(sql string) <-chan reviewResult {
		return beginReview(t.Context(), s, "query", map[string]any{"sql": sql, "limit": 1})
	}
	a := query("SELECT 1")
	first := approvalEvent(t, inbox, false)
	b := query("SELECT 2")
	second := approvalEvent(t, inbox, false)
	if first.Session != second.Session || first.Nonce == second.Nonce || first.SQL != "SELECT 1" || second.SQL != "SELECT 2" || first.Rows != 1 || first.Environment != "demo" {
		t.Fatal("misrouted concurrent operations")
	}
	second.Decide(true)
	if approvalEvent(t, inbox, true) != second || !strings.Contains(finishReview(t, b, true), `[["2"]]`) {
		t.Fatal("wrong operation executed")
	}
	first.Decide(false)
	approvalEvent(t, inbox, true)
	finishReview(t, a, false)
	b = query("SELECT 2")
	r := approvalEvent(t, inbox, false)
	second.Decide(true)
	r.Decide(false)
	approvalEvent(t, inbox, true)
	finishReview(t, b, false)
	// Consent does not turn a multi-statement request into a permitted query.
	b = query("SELECT 1; DELETE FROM orders")
	approvalEvent(t, inbox, false).Decide(true)
	approvalEvent(t, inbox, true)
	finishReview(t, b, false)
}

func TestApprovalProviderBoundary(t *testing.T) {
	for _, mode := range []string{"cancel", "timeout", "revoke", "disconnect", "eof", "policy", "discovery", "conn", "provider", "expiry"} {
		t.Run(mode, func(t *testing.T) {
			log := fakeOP(t)
			run(t, "", 0, "connections", "add", "reader", "--secret-ref", testSecretRef)
			dir, inbox := approvalInbox(t)
			flags := []string{"--conn", "reader"}
			params := map[string]any{"sql": "SELECT 'private_sql'"}
			path := filepath.Join(t.TempDir(), "policy.toml")
			switch mode {
			case "revoke":
				flags = []string{"--grant", createTestGrant(t).ID}
			case "timeout":
				flags = append(flags, "--timeout", "700ms")
			case "expiry":
				body := fmt.Sprintf("profile='reader'\nmode='database-role'\ntools=['query']\nexpires_at=%q", time.Now().Add(1500*time.Millisecond).UTC().Format(time.RFC3339Nano))
				if err := os.WriteFile(path, []byte(body), 0600); err != nil {
					t.Fatal(err)
				}
				flags = []string{"--policy", path}
			case "policy", "discovery":
				body := "profile='reader'\nmode='database-role'\ntools=['query']\nlimits.max_rows=2\n"
				if mode == "discovery" {
					body = "[[connections]]\nname='east'\n" + body
					params["connection"] = "east"
				}
				if err := os.WriteFile(path, []byte(body), 0600); err != nil {
					t.Fatal(err)
				}
				flags = []string{"--" + mode, path}
			}
			s, send := approvalSession(t, dir, flags...)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			done := beginReview(ctx, s, "query", params)
			r := approvalEvent(t, inbox, false)
			if r.Profile != "reader" || r.SQL != params["sql"] || mode == "discovery" && (r.Connection != "east" || r.Rows != 2) {
				t.Fatal("wrong review details")
			}
			raw, _ := json.Marshal(r)
			if bytes.Contains(raw, []byte(testSecretRef)) {
				t.Fatal("review exposed provider metadata")
			}
			if _, err := os.Stat(log); !os.IsNotExist(err) {
				t.Fatal("opened provider before approval")
			}
			switch mode {
			case "revoke":
				run(t, "", 0, "grants", "revoke", flags[1])
				r.Decide(true)
			case "policy", "discovery":
				if err := os.WriteFile(path, []byte("profile='reader'\nmode='catalog'\ntools=[]"), 0600); err != nil {
					t.Fatal(err)
				}
				r.Decide(true)
			case "provider":
				r.Decide(true) // Fake provider returns an invalid DSN.
			case "conn":
				r.Decide(false)
			case "cancel":
				cancel()
			case "eof":
				send.Close()
			case "disconnect":
				inbox.Close()
			}
			if mode != "disconnect" {
				approvalEvent(t, inbox, true)
			}
			r.Decide(true)
			if mode == "cancel" || mode == "eof" {
				select {
				case result := <-done:
					if result.err == nil && !result.r.IsError {
						t.Fatal("released cancelled call")
					}
				case <-time.After(3 * time.Second):
					t.Fatal("client call blocked")
				}
			} else {
				text := finishReview(t, done, false)
				if mode == "expiry" && !strings.Contains(text, "expired") {
					t.Fatal("lost policy expiry")
				}
				if mode == "timeout" && !strings.Contains(text, "timed out") {
					t.Fatal("lost tool timeout")
				}
			}
			if mode == "provider" {
				if raw, err := os.ReadFile(log); err != nil || string(raw) != "read "+testSecretRef+"\n" {
					t.Fatal("missing approved provider read")
				}
			} else if _, err := os.Stat(log); !os.IsNotExist(err) {
				t.Fatal("denied call contacted provider")
			}
		})
	}
}

func TestApprovalReport(t *testing.T) {
	reportMaskProfiles(t)
	original, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	const sql = "SELECT {{label:text}} AS email, 'private_cell' AS tag, 7 AS id"
	saveReportSQL(t, "orders", sql)
	dst := filepath.Join(t.TempDir(), "exports")
	if err := os.Mkdir(dst, 0700); err != nil {
		t.Fatal(err)
	}
	dir, inbox := approvalInbox(t)
	path := filepath.Join(t.TempDir(), "policy.toml")
	body := fmt.Sprintf(`profile="reader"
mode="reports-only"
tools=["run_report"]
reports=["orders"]
limits.max_rows=2
limits.max_bytes=2048
[output]
directory=%q
formats=["csv"]
max_rows=3
max_bytes=4096
[[output.masks]]
report="orders"
columns=["tag"]
`, dst)
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	auditDir := filepath.Join(t.TempDir(), "audit")
	t.Setenv("LAZYDB_AUDIT_DIR", auditDir)
	s, _ := approvalSession(t, dir, "--policy", path)
	list, err := s.ListTools(t.Context(), nil)
	if err != nil || len(list.Tools) != 1 || list.Tools[0].Name != "run_report" {
		t.Fatal("expanded report grant")
	}
	for _, a := range []map[string]any{{"name": "orders"}, {"name": "other"}, {"name": "orders", "mask": "private_tag"}} {
		finishReview(t, beginReview(t.Context(), s, "run_report", a), false)
	}
	params := []string{"label=private_input"}
	for _, mode := range []string{"reject", "edit", "mask", "approve"} {
		done := beginReview(t.Context(), s, "run_report", map[string]any{"name": "orders", "params": params})
		r := approvalEvent(t, inbox, false)
		if !strings.Contains(r.Scope, "reports-only") || r.SQL != sql || !slices.Equal(r.Params, params) || r.Directory != dst || r.Rows != 2 || r.FileBytes != 2048 || r.CombinedBytes != 2048 || !slices.Equal(r.Masks, []string{"tag", "Email"}) || !slices.Equal(r.Formats, []string{"csv"}) {
			t.Fatal("wrong bound report")
		}
		if entries, err := os.ReadDir(dst); err != nil || len(entries) != 0 {
			t.Fatal("premature report output")
		}
		switch mode {
		case "edit":
			saveReportSQL(t, "orders", sql+" WHERE 0")
		case "mask":
			cfg, err := config.Load()
			if err != nil {
				t.Fatal(err)
			}
			cfg.Connections[0] = config.Connection{Name: "reader", Env: "MASK_TEST_URL"}
			if err := config.Save(cfg); err != nil {
				t.Fatal(err)
			}
		}
		r.Decide(mode != "reject")
		approvalEvent(t, inbox, true)
		text := finishReview(t, done, mode == "approve")
		switch mode {
		case "edit":
			saveReportSQL(t, "orders", sql)
		case "mask":
			if err := config.Save(original); err != nil {
				t.Fatal(err)
			}
		case "approve":
			var receipt export.Summary
			if json.Unmarshal([]byte(text), &receipt) != nil || len(receipt.Files) != 1 || receipt.RowCount != 1 {
				t.Fatal("invalid report receipt")
			}
			raw, err := os.ReadFile(filepath.Join(dst, receipt.Files[0]))
			if err != nil || bytes.Count(raw, []byte("[REDACTED]")) != 2 || bytes.Contains(raw, []byte("private_")) {
				t.Fatal("unmasked report")
			}
		}
	}
	log, err := os.ReadFile(filepath.Join(auditDir, "audit.jsonl"))
	if err != nil || bytes.Contains(log, []byte("private_")) || bytes.Contains(log, []byte("SELECT")) || bytes.Contains(log, []byte(dst)) || bytes.Contains(log, []byte("orders")) {
		t.Fatal("review content reached audit")
	}
}

func TestApprovalReportGrant(t *testing.T) {
	reportMaskProfiles(t)
	const sql = "SELECT 'private_mail' AS email, 'private_value' AS private_label"
	saveReportSQL(t, "orders", sql)
	dst := grantOutputDir(t)
	out, _ := run(t, "", 0, append(reportGrantArgs(dst), "--limit", "2", "--json")...)
	var created struct{ Grant struct{ ID string } }
	if err := json.Unmarshal([]byte(out), &created); err != nil || created.Grant.ID == "" {
		t.Fatal("missing report grant")
	}
	dir, inbox := approvalInbox(t)
	s, _ := approvalSession(t, dir, "--grant", created.Grant.ID)
	request := map[string]any{"name": "orders"}
	for _, accept := range []bool{false, true} {
		done := beginReview(t.Context(), s, "run_report", request)
		r := approvalEvent(t, inbox, false)
		if !strings.Contains(r.Scope, "task grant") || r.Directory != dst || r.Rows != 2 ||
			!slices.Equal(r.Formats, []string{"csv"}) || !slices.Equal(r.Masks, []string{"private_label", "Email"}) {
			t.Fatal("review lost the grant limits or profile masks")
		}
		if files, err := os.ReadDir(dst); err != nil || len(files) != 0 {
			t.Fatal("export created before approval")
		}
		r.Decide(accept)
		approvalEvent(t, inbox, true)
		text := finishReview(t, done, accept)
		if accept {
			var receipt export.Summary
			if json.Unmarshal([]byte(text), &receipt) != nil || len(receipt.Files) != 1 {
				t.Fatal("missing approved receipt")
			}
			data, err := os.ReadFile(filepath.Join(dst, receipt.Files[0]))
			if err != nil || bytes.Count(data, []byte("[REDACTED]")) != 2 || bytes.Contains(data, []byte("private_mail")) || bytes.Contains(data, []byte("private_value")) {
				t.Fatal("approved report lost a required mask")
			}
		}
	}
}

func TestActivityShowsReviewWithoutSQL(t *testing.T) {
	isolatedCLI(t)
	t.Setenv(activity.Environment, "1")
	dir, inbox := approvalInbox(t)
	session, _ := approvalSession(t, dir, "--demo")
	done := beginReview(t.Context(), session, "query", map[string]any{"sql": "SELECT 'private_probe'"})
	req := approvalEvent(t, inbox, false)
	waitFor := func(pending bool) {
		t.Helper()
		deadline := time.After(4 * time.Second)
		tick := time.NewTicker(25 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-deadline:
				t.Fatalf("activity did not reflect pending=%v", pending)
			case <-tick.C:
				snapshot, err := activity.Read()
				if err != nil {
					t.Fatal(err)
				}
				if strings.Contains(fmt.Sprint(snapshot), "private_probe") {
					t.Fatal("query text leaked into activity")
				}
				if pending && len(snapshot.Review) == 1 && snapshot.Review[0].Tool == "query" {
					return
				}
				if !pending && len(snapshot.Review) == 0 && len(snapshot.Recent) == 1 && snapshot.Recent[0].Status == "denied" {
					return
				}
			}
		}
	}
	waitFor(true)
	req.Decide(false)
	approvalEvent(t, inbox, true)
	finishReview(t, done, false)
	waitFor(false)
}
