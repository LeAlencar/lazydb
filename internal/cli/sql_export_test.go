//go:build linux || darwin

package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/export"
	"github.com/lealencar/lazydb/internal/mcpserver"
)

func sqlExportGrant(t *testing.T, dir, ttl, budget string) mcpserver.Grant {
	t.Helper()
	out, _ := run(t, "", 0, "grants", "create", "--conn", "reader", "--task", "review-42", "--ttl", ttl,
		"--tool", "propose_export", "--allow-sql", "--output-dir", dir, "--output-format", "csv",
		"--output-format", "html", "--mask", "private_label", "--limit", "2", "--max-bytes", budget, "--timeout", "5s", "--json")
	checkHelpSchema(t, readCommandHelp(t, "grants create").Forms[0].Result, out, true)
	var receipt struct{ Grant mcpserver.Grant }
	if json.Unmarshal([]byte(out), &receipt) != nil || strings.Contains(out, "private_") {
		t.Fatal("invalid or unsafe export grant receipt")
	}
	g := receipt.Grant
	if g.ID == "" || !g.AllowSQL || !slices.Equal(g.Tools, []string{"propose_export"}) || g.Report != "" ||
		!slices.Equal(g.Formats, []string{"csv", "html"}) || g.MaxRows != 2 || g.TimeoutMS != 5000 {
		t.Fatal("unexpected export scope")
	}
	return g
}

func noSQLExportFiles(t *testing.T, dir string) {
	t.Helper()
	if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
		t.Fatal("unexpected export files")
	}
}

func TestSQLExportReview(t *testing.T) {
	isolatedCLI(t)
	t.Setenv("SQL_EXPORT_DEMO", db.DemoDSN)
	run(t, "", 0, "connections", "add", "reader", "--env", "SQL_EXPORT_DEMO")
	output := grantOutputDir(t)
	audit := filepath.Join(t.TempDir(), "audit")
	t.Setenv("LAZYDB_AUDIT_DIR", audit)
	g := sqlExportGrant(t, output, "5m", "65536")
	dir, inbox := approvalInbox(t)
	s, _ := approvalSession(t, dir, "--grant", g.ID, "--keep-receipts", "5")
	list, err := s.ListTools(t.Context(), nil)
	if err != nil || len(list.Tools) != 1 || list.Tools[0].Name != "propose_export" || list.Tools[0].Annotations.ReadOnlyHint {
		t.Fatal("unexpected export tool set or side effect annotation")
	}
	raw, _ := json.Marshal(list)
	if bytes.Contains(raw, []byte("private_")) || !bytes.Contains(raw, []byte(`"required":["sql"]`)) {
		t.Fatal("unsafe export discovery")
	}
	const sql = "  SELECT id, 'private_cell' AS private_label, customer_id AS PRIVATE_LABEL, 'private_visible' AS tag\nFROM orders ORDER BY id"
	request := map[string]any{"sql": sql}
	for _, extra := range []string{"path", "filename", "csv", "directory", "connection", "dsn", "profile", "role", "approve", "decision", "grant", "mask", "format", "limit", "timeout", "max_bytes", "params"} {
		finishReview(t, beginReview(t.Context(), s, "propose_export", map[string]any{"sql": sql, extra: "private_value"}), false)
	}
	for _, bad := range []string{"", "DELETE FROM orders", "SELECT 1\x00"} {
		finishReview(t, beginReview(t.Context(), s, "propose_export", map[string]any{"sql": bad}), false)
	}

	// A fresh inbox decision binds the exact statement and all output settings.
	var last string
	for _, mode := range []string{"reject", "edited SQL", "edited mask", "edited destination", "approve"} {
		done := beginReview(t.Context(), s, "propose_export", request)
		r := approvalEvent(t, inbox, false)
		if r.Tool != "propose_export" || r.SQL != sql || r.Profile != "reader" || r.Report != "" || r.Nonce == last ||
			!strings.Contains(r.Scope, "arbitrary read-only SQL") || !strings.Contains(r.Scope, g.Task) ||
			r.Directory != output || !slices.Equal(r.Formats, g.Formats) || !slices.Equal(r.Masks, []string{"private_label"}) ||
			r.Rows != 2 || r.FileBytes != 65536 || r.CombinedBytes != 65536 || r.ExpiresAt == nil || !r.ExpiresAt.Equal(g.ExpiresAt) {
			t.Fatal("incomplete or stale review")
		}
		last = r.Nonce
		noSQLExportFiles(t, output)
		switch mode {
		case "edited SQL":
			r.SQL += " LIMIT 1"
		case "edited mask":
			r.Masks[0] = "id"
		case "edited destination":
			r.Directory = dir
		}
		r.Decide(mode != "reject")
		approvalEvent(t, inbox, true)
		text := finishReview(t, done, mode == "approve")
		if mode != "approve" {
			continue
		}
		var receipt export.Summary
		if json.Unmarshal([]byte(text), &receipt) != nil || len(receipt.Files) != 2 || receipt.RowCount != 2 || !receipt.Truncated ||
			receipt.Metadata == nil || receipt.Metadata.Limit != 2 || receipt.Metadata.MaxBytes != 65536 ||
			!slices.Equal(receipt.Metadata.MaskedColumns, []int{1, 2}) || strings.Contains(text, "orders") {
			t.Fatal("wrong or unsafe export receipt")
		}
		for i, name := range receipt.Files {
			if filepath.Base(name) != name || filepath.Ext(name) != "."+g.Formats[i] {
				t.Fatal("unsafe file ID")
			}
			path := filepath.Join(output, name)
			info, err := os.Stat(path)
			if err != nil || info.Mode().Perm() != 0600 {
				t.Fatal("missing or public export")
			}
			data, err := os.ReadFile(path)
			if err != nil || bytes.Count(data, []byte("[REDACTED]")) != 4 || bytes.Contains(data, []byte("private_cell")) || !bytes.Contains(data, []byte("private_visible")) {
				t.Fatal("output did not match the reviewed query and masks")
			}
		}
	}
	// Even an identical retry after success needs a fresh decision.
	done := beginReview(t.Context(), s, "propose_export", request)
	retry := approvalEvent(t, inbox, false)
	if retry.Nonce == last {
		t.Fatal("reused decision")
	}
	retry.Decide(false)
	approvalEvent(t, inbox, true)
	finishReview(t, done, false)
	files, err := os.ReadDir(output)
	if err != nil || len(files) != 2 {
		t.Fatal("rejected retry changed completed exports")
	}
	entries := deliveryList(t, "--source=mcp", "--conn=reader")
	if len(entries) != 1 || entries[0].Report != "" || entries[0].HasPaths() || entries[0].RowCount != 2 ||
		!slices.Equal(entries[0].Metadata.MaskedColumns, []int{1, 2}) || len(entries[0].Files) != 2 {
		t.Fatal("expected only the approved SQL export in history", entries)
	}
	data, err := os.ReadFile(filepath.Join(audit, "audit.jsonl"))
	if err != nil || !bytes.Contains(data, []byte(`"action":"propose_export"`)) || bytes.Contains(data, []byte("private_")) ||
		bytes.Contains(data, []byte("SELECT")) || bytes.Contains(data, []byte(g.ID)) || bytes.Contains(data, []byte(files[0].Name())) {
		t.Fatal("missing or unsafe audit")
	}
}

func TestSQLExportWithdrawn(t *testing.T) {
	for _, mode := range []string{"missing inbox", "cancel", "revoke", "expire", "production", "profile", "directory", "mask"} {
		t.Run(mode, func(t *testing.T) {
			log := fakeOP(t)
			run(t, "", 0, "connections", "add", "reader", "--secret-ref", testSecretRef)
			output := grantOutputDir(t)
			ttl := "5m"
			if mode == "expire" {
				ttl = "1500ms"
			}
			g := sqlExportGrant(t, output, ttl, "65536")
			if _, msg := run(t, "", 2, "mcp", "--grant", g.ID); !strings.Contains(msg, "permission_denied") || !strings.Contains(msg, "--require-approval") {
				t.Fatal("grant accepted without review")
			}
			dir, inbox := approvalInbox(t)
			if mode == "missing inbox" {
				inbox.Close()
			}
			s, _ := approvalSession(t, dir, "--grant", g.ID)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			done := beginReview(ctx, s, "propose_export", map[string]any{"sql": "SELECT 'private_cell' AS private_label"})
			if mode != "missing inbox" {
				r := approvalEvent(t, inbox, false)
				switch mode {
				case "cancel":
					cancel()
				case "revoke":
					run(t, "", 0, "grants", "revoke", g.ID)
				case "production", "profile":
					c := config.Connection{Name: "reader", SecretRef: testSecretRef, Production: true}
					if mode == "profile" {
						c = config.Connection{Name: "reader", Env: "LAZYDB_DSN"}
					}
					if err := config.Save(&config.Config{Connections: []config.Connection{c}}); err != nil {
						t.Fatal(err)
					}
				case "directory":
					if os.Rename(output, output+".old") != nil || os.Mkdir(output, 0700) != nil {
						t.Fatal("replace output directory")
					}
				case "mask":
					path, _ := config.Path()
					record := filepath.Join(filepath.Dir(path), "grants", g.ID+".json")
					data, err := os.ReadFile(record)
					if err != nil || os.WriteFile(record, bytes.ReplaceAll(data, []byte("private_label"), []byte("other_label")), 0600) != nil {
						t.Fatal("change grant mask")
					}
				}
				if mode != "expire" && mode != "cancel" && mode != "revoke" {
					r.Decide(true)
				}
				approvalEvent(t, inbox, true)
				r.Decide(true) // A late decision cannot restore the call.
			}
			if mode == "cancel" {
				select {
				case result := <-done:
					if result.err == nil || result.r != nil {
						t.Fatal("cancelled request returned a receipt")
					}
				case <-time.After(3 * time.Second):
					t.Fatal("blocked cancelled call")
				}
			} else {
				finishReview(t, done, false)
			}
			if _, err := os.Stat(log); !os.IsNotExist(err) {
				t.Fatal("denied proposal reached provider")
			}
			noSQLExportFiles(t, output)
			if mode == "directory" {
				noSQLExportFiles(t, output+".old")
			}
		})
	}
}

func TestSQLExportCleanup(t *testing.T) {
	for _, tc := range []struct{ name, sql, budget string }{
		{"missing mask", "SELECT 1 AS id WHERE 0", "65536"},
		{"driver", "SELECT private_cell AS private_label", "65536"},
		{"multiple statements", "SELECT 1 AS private_label; DELETE FROM orders", "65536"},
		{"budget", "SELECT 1 AS private_label", "1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			isolatedCLI(t)
			t.Setenv("SQL_EXPORT_DEMO", db.DemoDSN)
			run(t, "", 0, "connections", "add", "reader", "--env", "SQL_EXPORT_DEMO")
			output := grantOutputDir(t)
			g := sqlExportGrant(t, output, "5m", tc.budget)
			dir, inbox := approvalInbox(t)
			s, _ := approvalSession(t, dir, "--grant", g.ID)
			done := beginReview(t.Context(), s, "propose_export", map[string]any{"sql": tc.sql})
			approvalEvent(t, inbox, false).Decide(true)
			approvalEvent(t, inbox, true)
			finishReview(t, done, false)
			noSQLExportFiles(t, output)
		})
	}
}
