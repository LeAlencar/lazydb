package mcpserver

import (
	"context"
	"database/sql/driver"
	"errors"
	"os"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"modernc.org/sqlite"
)

// SQLite registers functions process-wide. Route each call to its own
// test's gate, and reuse the registration across go test -count runs.
var reportSteps sync.Map // test name -> func() error

func init() {
	sqlite.MustRegisterScalarFunction("lazydb_test_step", 1, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
		step, ok := reportSteps.Load(args[0])
		if !ok {
			return nil, errors.New("unknown report step")
		}
		return int64(1), step.(func() error)()
	})
}

func TestReportCancellation(t *testing.T) {
	for _, mode := range []string{"request", "shutdown", "timeout"} {
		t.Run(mode, func(t *testing.T) {
			_, dir := reportFixtures(t, "SELECT sum(lazydb_test_step({{key:text}})) AS secret FROM orders")
			p := loadPolicy(t, reportsPolicy(dir))
			synctest.Test(t, func(t *testing.T) {
				testReportCancellation(t, mode, dir, p)
			})
		})
	}
}

func testReportCancellation(t *testing.T, mode, dir string, p *Policy) {
	timeout := 5 * time.Second
	if mode == "timeout" {
		timeout = 250 * time.Millisecond
	}
	started, release := make(chan struct{}), make(chan struct{})
	resume := sync.OnceFunc(func() { close(release) })
	var steps int
	reportSteps.Store(t.Name(), func() error {
		steps++
		if steps == 1 {
			close(started)
			select {
			case <-release:
			case <-time.After(9 * time.Second):
				return errors.New("report step was never released")
			}
		}
		return nil
	})
	defer reportSteps.Delete(t.Name())
	s, stop := connectPolicy(t, demo(t), timeout, p)
	defer resume()
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	report := &mcp.CallToolParams{
		Name:      "run_report",
		Arguments: args{"name": "orders", "params": []string{"key=" + t.Name()}},
	}
	var result *mcp.CallToolResult
	var err error
	done := make(chan struct{})
	go func() {
		defer close(done)
		result, err = s.CallTool(ctx, report)
	}()

	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("SQLite never started the aggregate")
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 3 {
		t.Fatalf("expected three partial files during query: %v, %v", files, err)
	}
	switch mode {
	case "request":
		cancel()
	case "shutdown":
		stop()
	case "timeout":
		time.Sleep(timeout) // advance only the synctest clock
	}

	// Drain the cancellation notification and driver interrupt before
	// letting SQLite advance to the next input row. No other timer can fire.
	synctest.Wait()
	resume()
	synctest.Wait()
	select {
	case <-done:
	default:
		t.Fatal("run_report did not return after cancellation")
	}
	if steps != 1 {
		t.Fatalf("SQLite processed %d rows, want only the first", steps)
	}
	assertEmpty(t, dir)
	switch mode {
	case "request":
		if result != nil || !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled call: %v, %v", result, err)
		}
	case "shutdown":
		if result != nil || !errors.Is(err, mcp.ErrConnectionClosed) {
			t.Fatalf("shutdown call: %v, %v", result, err)
		}
		closed := make(chan error, 1)
		go func() { closed <- s.Wait() }()
		select {
		case err := <-closed:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(time.Second):
			t.Fatal("session did not stop")
		}
		return
	case "timeout":
		if err != nil || result == nil || !result.IsError || len(result.Content) != 1 || result.StructuredContent != nil {
			t.Fatalf("expected timeout error, got %+v, %v", result, err)
		}
		fields, _ := result.Meta["error"].(map[string]any)
		message, ok := result.Content[0].(*mcp.TextContent)
		if !ok || fields["code"] != "timeout" || message.Text != "database operation timed out" {
			t.Fatalf("expected timeout error, got %+v", result)
		}
		checkToolRecovery(t, result, "inspect_outputs")
	}

	// The same session must release its report lock and be able to run the
	// same aggregate to completion on all seven demo rows.
	next, stopNext := context.WithTimeout(t.Context(), 2*time.Second)
	defer stopNext()
	if r, err := s.CallTool(next, report); err != nil || r == nil || r.IsError || r.StructuredContent == nil {
		t.Fatalf("report after cancellation: %+v, %v", r, err)
	}
	if steps != 8 {
		t.Fatalf("SQLite processed %d rows after cancellation, want seven", steps-1)
	}
}
