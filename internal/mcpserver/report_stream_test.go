package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/lealencar/lazydb/internal/export"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Block SQLite on row 257, after the first batch has been masked and flushed.
// Count every step to detect further reads after cancellation or denial.
func TestReportStreamInterruption(t *testing.T) {
	for _, mode := range []string{"request", "expiry"} {
		t.Run(mode, func(t *testing.T) {
			_, dir := reportFixtures(t, `WITH RECURSIVE seq(n) AS (
				VALUES(1) UNION ALL SELECT n+1 FROM seq WHERE n < 300
			) SELECT n, lazydb_test_step({{key:text}}) AS step,
				{{label:text}} AS secret FROM seq`)
			body := strings.Replace(reportsPolicy(dir), "max_rows=2", "max_rows=300", 1)
			synctest.Test(t, func(t *testing.T) {
				testReportStreamInterruption(t, mode, dir, body)
			})
		})
	}
}

func testReportStreamInterruption(t *testing.T, mode, dir, body string) {
	policy := body
	if mode == "expiry" {
		policy = fmt.Sprintf("expires_at=%q\n", time.Now().Add(time.Second).Format(time.RFC3339)) + body
	}
	pool := demo(t)
	s, _ := connectPolicy(t, pool, 5*time.Second, loadPolicy(t, policy))
	in := args{"name": "orders", "params": []string{"key=" + t.Name(), "label=private_value"}}
	release := make(chan struct{})
	steps := 0
	reportSteps.Store(t.Name(), func() error {
		steps++
		if steps == 257 {
			<-release
		}
		return nil
	})
	defer reportSteps.Delete(t.Name())

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var result *mcp.CallToolResult
	var err error
	done := make(chan struct{})
	go func() {
		defer close(done)
		result, err = s.CallTool(ctx, &mcp.CallToolParams{Name: "run_report", Arguments: in})
	}()
	synctest.Wait()
	if steps != 257 {
		close(release)
		t.Fatal("report never reached the second batch")
	}
	for _, ext := range []string{"csv", "html"} {
		files, err := filepath.Glob(filepath.Join(dir, "*."+ext))
		if err != nil || len(files) != 1 {
			t.Errorf("expected one partial %s file", ext)
			continue
		}
		data, err := os.ReadFile(files[0])
		if err != nil || bytes.Count(data, []byte("[REDACTED]")) != 256 || bytes.Contains(data, []byte("private_value")) {
			t.Errorf("expected a masked first batch in %s", ext)
		}
	}
	if mode == "expiry" {
		time.Sleep(time.Second) // only the synctest clock advances
	} else {
		cancel()
	}
	synctest.Wait()
	close(release)
	synctest.Wait()
	select {
	case <-done:
	default:
		t.Fatal("interrupted report did not return")
	}
	assertEmpty(t, dir)
	if mode == "expiry" {
		if err != nil || result == nil || !result.IsError || result.StructuredContent != nil || len(result.Content) != 1 {
			t.Fatal("expected a failed tool call with no receipt")
		}
		fields, _ := result.Meta["error"].(map[string]any)
		msg, ok := result.Content[0].(*mcp.TextContent)
		if !ok || msg.Text != errExpired.Error() || fields["code"] != "permission_denied" || fields["action"] != "check_permissions" {
			t.Fatal("expected a policy denial without report details")
		}
		assertTools(t, s)
		checkToolError(t, s, "run_report", in, "permission_denied", "check_permissions")
		assertEmpty(t, dir)
		if steps != 257 {
			t.Fatal("expired session reached the query again")
		}
		s, _ = connectPolicy(t, pool, 5*time.Second, loadPolicy(t, body))
	} else if result != nil || !errors.Is(err, context.Canceled) {
		t.Fatal("unexpected response to cancelled request")
	}
	var receipt export.Summary
	raw := call(t, s, "run_report", in, false)
	if json.Unmarshal([]byte(raw), &receipt) != nil || receipt.RowCount != 300 || receipt.Truncated ||
		len(receipt.Files) != 3 || steps != 257+300 || strings.Contains(raw, "private_value") {
		t.Fatal("the next authorized report did not complete cleanly")
	}
}
