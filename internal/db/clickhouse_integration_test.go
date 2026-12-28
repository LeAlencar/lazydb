//go:build clickhouse_integration

package db

import (
	"context"
	"errors"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/lealencar/lazydb/internal/errcode"
)

// scripts/test-clickhouse.sh prepares this fixture and an unprivileged user
// inside a disposable container. Never fall back to a configured connection.
func TestClickHouseIntegration(t *testing.T) {
	dsn := os.Getenv("LAZYDB_TEST_CLICKHOUSE_DSN")
	cfg, err := clickHouseConfig(dsn)
	if err != nil || cfg.Host() != "127.0.0.1" || cfg.Database() != "Analytics" || cfg.username != "reader" {
		t.Fatal("run scripts/test-clickhouse.sh to create the isolated fixture")
	}
	ctx := t.Context()
	b, err := Open(ctx, dsn, false)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if b.Driver() != "clickhouse" || b.DefaultSchema() != "Analytics" {
		t.Fatal("wrong driver or database")
	}
	databases, err := b.ListDatabases(ctx)
	if err != nil || !slices.Contains(databases, "Analytics") || slices.Contains(databases, "system") {
		t.Fatal(databases, err)
	}
	tables, err := b.ListTables(ctx, "Analytics")
	if err != nil || !slices.Contains(tables, TableInfo{Schema: "Analytics", Name: "Events"}) || !slices.Contains(tables, TableInfo{Schema: "Analytics", Name: "Recent", IsView: true}) {
		t.Fatal(tables, err)
	}
	cols, err := b.DescribeTable(ctx, "Analytics", "Events")
	if err != nil || len(cols) != 5 || cols[0].Name != "id" || cols[0].IsPrimary || !cols[1].IsNullable {
		t.Fatal(cols, err)
	}
	if n, err := b.CountRows(ctx, "Analytics", "Events"); err != nil || n != 3 {
		t.Fatal(n, err)
	}
	view := TableQuery{Sort: "id"}
	page, err := view.BrowsePage(ctx, b, "Analytics", "Events", cols, 2, 0, PageCursor{})
	if err != nil || !page.Truncated || len(page.Rows) != 2 || !page.IsNull(0, 1) || page.IsNull(1, 1) || page.Rows[1][1] != "NULL" ||
		page.Rows[0][3] != `["a","b"]` || page.Rows[0][4] != "2026-01-01 01:02:03.123" {
		t.Fatal(page, err)
	}
	page, err = view.BrowsePage(ctx, b, "Analytics", "Events", cols, 2, 1, PageCursor{})
	if err != nil || page.Truncated || len(page.Rows) != 1 || page.Rows[0][0] != "18446744073709551615" || page.Rows[0][2] != "12345678901234567890.0123" {
		t.Fatal(page, err)
	}
	view.Filters = []Filter{{Column: "label", Op: OpContains, Value: "'Brien_%"}, {Column: "id", Op: OpGreater, Value: "1"}}
	if n, err := view.Count(ctx, b, "Analytics", "Events"); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	page, err = view.Page(ctx, b, "Analytics", "Events", cols, 1, 0)
	if err != nil || len(page.Rows) != 1 || page.Rows[0][1] != "O'Brien_%" {
		t.Fatal(page, err)
	}
	const value = "abc'\\N\t\n雪"
	bound, err := b.(*clickHouseBackend).readQuery(ctx, "SELECT {p1:String}", readOptions{limit: 1, args: []any{value}})
	if err != nil || len(bound.Rows) != 1 || bound.Rows[0][0] != value {
		t.Fatal("parameter round trip", err)
	}
	if _, err := b.ExecuteQuery(ctx, "SELECT * FROM Analytics.Hidden"); errcode.Classify(err, errcode.Failed) != errcode.PermissionDenied {
		t.Fatal("expected server permission denial", err)
	}
	if _, err := b.ExecuteQuery(ctx, "SELECT 1 SETTINGS readonly=0"); err == nil {
		t.Fatal("allowed settings changes")
	}
	q, err := b.ReadQuery(ctx, "SELECT number FROM numbers(10000)", 3)
	if err != nil || len(q.Rows) != 3 || !q.Truncated {
		t.Fatal(q, err)
	}
	deadline, cancel := context.WithTimeout(ctx, 80*time.Millisecond)
	defer cancel()
	if _, err := b.ReadQuery(deadline, "SELECT sleep(1)", 1); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected timeout, got %v", err)
	}
}
