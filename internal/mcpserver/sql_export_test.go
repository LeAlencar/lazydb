//go:build linux || darwin

package mcpserver

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/lealencar/lazydb/internal/approval"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Revoke inside the SQLite callback after the files are reserved. Even if the
// driver finishes before the next grant poll, no file or receipt may escape.
func TestSQLExportInterrupted(t *testing.T) {
	for _, mode := range []string{"revoke", "receipt budget"} {
		t.Run(mode, func(t *testing.T) {
			_, output := reportFixtures(t, "SELECT 1")
			t.Setenv("REPORT_GRANT_DEMO", db.DemoDSN)
			saveReportProfile(t, reportProfile)
			reviews, err := os.MkdirTemp("", "ldb-")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { os.RemoveAll(reviews) })
			inbox, err := approval.Listen(t.Context(), reviews)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(inbox.Close)
			budget := int64(65536)
			if mode == "receipt budget" {
				budget = 100 // The CSV fits, but the CSV and receipt together do not.
			}
			scope := GrantScope{Profile: "reader", Task: "test", Tools: []string{SQLExportTool}, AllowSQL: true, TimeoutMS: 5000, MaxRows: 2, MaxBytes: budget}
			g, err := CreateSQLExportGrant(scope, time.Minute, output, []string{"csv"}, []string{"secret"})
			if err != nil {
				t.Fatal(err)
			}
			s, _ := connectStdio(t, t.Context(), func(ctx context.Context, in io.Reader, out io.Writer) error {
				return ServeReviewed(ctx, "test", time.Minute, in, out, ReviewOptions{GrantID: g.ID, Directory: reviews})
			})
			assertTools(t, s, SQLExportTool)
			deniedTool(t, s, "query")
			deniedTool(t, s, "run_report")
			existing := filepath.Join(output, "existing.csv")
			if err := os.WriteFile(existing, []byte("keep"), 0600); err != nil {
				t.Fatal(err)
			}
			started := make(chan bool, 1)
			reportSteps.Store(t.Name(), func() error {
				files, err := os.ReadDir(output)
				started <- err == nil && len(files) == 2
				if mode == "revoke" {
					_, err = RevokeGrant(g.ID)
				}
				return err
			})
			defer reportSteps.Delete(t.Name())
			done := make(chan *mcp.CallToolResult, 1)
			go func() {
				r, _ := s.CallTool(t.Context(), &mcp.CallToolParams{Name: SQLExportTool,
					Arguments: args{"sql": "SELECT lazydb_test_step('" + t.Name() + "') AS secret"}})
				done <- r
			}()
			select {
			case e := <-inbox.Events:
				e.Request.Decide(true)
			case <-time.After(3 * time.Second):
				t.Fatal("missing review")
			}
			select {
			case r := <-done:
				if r == nil || !r.IsError || r.StructuredContent != nil {
					t.Fatal("unexpected receipt")
				}
			case <-time.After(6 * time.Second):
				t.Fatal("export did not stop")
			}
			if len(started) != 1 || !<-started {
				t.Fatal("did not exercise a live query with reserved output")
			}
			if files, err := os.ReadDir(output); err != nil || len(files) != 1 {
				t.Fatal("left partial files")
			}
			if data, err := os.ReadFile(existing); err != nil || string(data) != "keep" {
				t.Fatal("modified existing file")
			}
			if mode == "revoke" {
				assertTools(t, s)
				checkToolError(t, s, SQLExportTool, args{"sql": "SELECT 1 AS secret"}, "permission_denied", "check_permissions")
			}
		})
	}
}
