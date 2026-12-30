package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/errcode"
	"github.com/lealencar/lazydb/internal/reporttemplate"
)

const batchSalesRequirements = `[[require]]
schema = "main"
table = "Sales"
column = "Amount"
type = "INT"

[[require]]
schema = "main"
table = "Sales"
column = "Email"
`

func saveBatchRequirements(t *testing.T, name, sql, raw string) string {
	t.Helper()
	path := filepath.Join(saveReportSQL(t, name, sql), name+".requirements.toml")
	if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestBatchCheckGuards(t *testing.T) {
	reportMaskProfiles(t)
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	cfg.Connections[1].Production = true
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	const sql = "SELECT id FROM orders WHERE id = {{private:int}}"
	const req = "[[require]]\nschema='main'\ntable='orders'\ncolumn='id'"
	saveReportSQL(t, "orders", sql)
	base := []string{"batch", "check", "orders"}
	run(t, "", 2, append(base, "--clients", "acme")...)
	path := saveBatchRequirements(t, "orders", sql, req)
	for _, invalid := range [][]string{
		{}, {"--target", "reader", "--target", "acme/prod"}, {"--clients", "beta", "--allow-production"},
		{"--target", "beta/prod"}, {"--target", "reader", "--target", "second"}, {"--clients", "acme", "--demo"},
		{"--clients", "acme", "--clients", "beta"}, {"--target", "plain", "--dry-run"}, {"--target", "plain", "--param", "private=1"},
		{"--target", "plain", "--output-dir", t.TempDir()}, {"--target", "plain", "--concurrency", "9"}, {"--target", "plain", "--timeout", "2h"},
		{"--clients", "acme", "--retry-failed", "private"}, {"--target", "plain", "--limit", "2"}, {"--clients", "acme", "--format", "csv"},
	} {
		_, msg := run(t, "", 2, slices.Concat(base, invalid)...)
		if strings.Contains(msg, "private") {
			t.Fatal(msg)
		}
	}
	out, _ := run(t, "", 0, append(base, "--target", "beta/prod", "--allow-production", "--format", "table")...)
	if !strings.Contains(out, "beta / second (PROD) · compatible") {
		t.Fatal(out)
	}
	if err := os.WriteFile(path, []byte(strings.Repeat(" ", 64<<10)+req), 0600); err != nil {
		t.Fatal(err)
	}
	run(t, "", 2, append(base, "--clients", "acme")...)
	// Offline planning must not depend on the invalid sidecar or a live URL.
	t.Setenv("MASK_TEST_URL", "")
	run(t, "", 0, "batch", "report", "orders", "--clients", "acme", "--param", "private=1", "--dry-run", "--output-dir", ".", "--output-format", "csv")
	if err := os.WriteFile(path, []byte(req), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path, path+".moved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path+".moved", path); err == nil {
		run(t, "", 2, append(base, "--clients", "acme")...)
	}
}

func TestBatchCheckCancellationAndDeadline(t *testing.T) {
	reportMaskProfiles(t)
	saveBatchRequirements(t, "orders", "SELECT id FROM orders", "[[require]]\nschema='main'\ntable='orders'\ncolumn='id'")
	for _, code := range []errcode.Code{errcode.Cancelled, errcode.Timeout} {
		args := []string{"batch", "check", "orders", "--clients", "acme,beta", "--json"}
		ctx := t.Context()
		if code == errcode.Cancelled {
			stopped, cancel := context.WithCancel(ctx)
			cancel()
			ctx = stopped
		} else {
			args = append(args, "--timeout=1ns")
		}
		var out, stderr bytes.Buffer
		var result batchCheckResult
		if Run(ctx, "test", args, nil, &out, &stderr) != 1 || json.Unmarshal(out.Bytes(), &result) != nil || result.Unknown != 2 {
			t.Fatal(out.String(), stderr.String())
		}
		for _, item := range result.Targets {
			if item.Status != "unknown" || len(item.Reasons) != 1 || item.Reasons[0].ErrorCode != code {
				t.Fatal(item)
			}
		}
	}
}

type batchCheckCatalog struct {
	columns   []db.ColumnInfo
	err       error
	describes int
}

func (*batchCheckCatalog) ListSchemas(context.Context) ([]string, error) {
	return []string{"main"}, nil
}
func (*batchCheckCatalog) ListTables(context.Context, string) ([]db.TableInfo, error) {
	return []db.TableInfo{{Schema: "main", Name: "Sales"}}, nil
}
func (f *batchCheckCatalog) DescribeTable(context.Context, string, string) ([]db.ColumnInfo, error) {
	f.describes++
	return f.columns, f.err
}

func TestBatchCheckPartialMetadata(t *testing.T) {
	req := []reporttemplate.Requirement{{Schema: "main", Table: "Sales", Column: "Amount", Type: "INT"}, {Schema: "main", Table: "Sales", Column: "Email"}}
	cols := []db.ColumnInfo{{Name: "Amount", DataType: "INT", Default: "private"}, {Name: "Email"}}
	for _, tc := range []struct {
		cols   []db.ColumnInfo
		err    error
		reason string
		code   errcode.Code
	}{
		{nil, nil, "columns_unavailable", ""},
		{cols, os.ErrPermission, "columns_unavailable", errcode.PermissionDenied},
		{cols, errors.ErrUnsupported, "unsupported_metadata", ""},
		{cols, errors.New("private"), "columns_unavailable", errcode.Failed},
		{cols, context.DeadlineExceeded, "columns_unavailable", errcode.Timeout},
		{cols, context.Canceled, "columns_unavailable", errcode.Cancelled},
		{[]db.ColumnInfo{{Name: "Amount"}, {Name: "Email"}}, nil, "type_unavailable", ""},
		{append(slices.Clone(cols), cols[0]), nil, "columns_unavailable", ""},
	} {
		c := &batchCheckCatalog{columns: tc.cols, err: tc.err}
		status, reasons := checkRequirements(t.Context(), c, req)
		if status != "unknown" || len(reasons) != 1 || reasons[0].Code != tc.reason || reasons[0].ErrorCode != tc.code || c.describes != 1 {
			t.Fatal(status, reasons)
		}
	}
	c := &batchCheckCatalog{columns: cols}
	status, reasons := checkRequirements(t.Context(), c, req)
	if status != "compatible" || len(reasons) != 0 || c.describes != 1 {
		t.Fatal(status, reasons)
	}
	for i := range req {
		req[i].Schema = "Main"
	}
	status, reasons = checkRequirements(t.Context(), c, req)
	if status != "incompatible" || len(reasons) != 1 || reasons[0].Code != "missing_schema" || c.describes != 1 {
		t.Fatal(status, reasons)
	}
}
