package plan

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/lealencar/lazydb/internal/db"
)

func TestInspectJSONSQLite(t *testing.T) {
	const detail = "SEARCH São Paulo\n\x1b[31m"
	b := backend{driver: "sqlite", read: func(ctx context.Context, sql string, limit int) (*db.QueryResult, error) {
		if ctx != t.Context() || sql != "EXPLAIN QUERY PLAN SELECT ';'" || limit != maxLines {
			t.Fatalf("unexpected request: %q, limit %d", sql, limit)
		}
		return &db.QueryResult{Rows: [][]string{
			{"7", "3", "0", detail},
			{"3", "0", "0", "SUBQUERY"},
			{"10", "3", "0", "SCAN orders"},
		}, Truncated: true}, nil
	}}
	result, err := InspectJSON(t.Context(), b, "SELECT ';'; -- end")
	if err != nil || !result.Truncated || result.Driver != "sqlite" {
		t.Fatalf("estimate = %+v, %v", result, err)
	}
	var roots []sqliteNode
	if err := json.Unmarshal(result.Plan, &roots); err != nil || len(roots) != 1 || len(roots[0].Children) != 2 ||
		roots[0].Children[0].Detail != detail || roots[0].Children[1].ID != 10 {
		t.Fatalf("unexpected operator tree: %s, %v", result.Plan, err)
	}
}

func TestInspectJSONPostgres(t *testing.T) {
	const raw = `[{"Plan":{"Node Type":"Limit","Total Cost":1.20,"Plans":[{"Node Type":"Seq Scan","Plan Rows":9007199254740993}]},"Extra":42}]`
	row := raw
	b := backend{driver: "postgres", read: func(_ context.Context, sql string, limit int) (*db.QueryResult, error) {
		if sql != "EXPLAIN (FORMAT JSON, COSTS TRUE) SELECT 1" || limit != maxLines {
			t.Fatalf("unexpected request: %q, limit %d", sql, limit)
		}
		return &db.QueryResult{Rows: [][]string{{row}}}, nil
	}}
	result, err := InspectJSON(t.Context(), b, "SELECT 1;")
	if err != nil || string(result.Plan) != raw || result.Truncated || result.Driver != "postgres" {
		t.Fatalf("PostgreSQL estimate = %s, %v", result.Plan, err)
	}
	for _, row = range []string{"invalid", "null", "[]", `[{"Plan":{}}]`, `{"Plan":{}}`} {
		if _, err := InspectJSON(t.Context(), b, "SELECT 1"); !errors.Is(err, errMalformed) {
			t.Fatalf("expected malformed result for %q, got %v", row, err)
		}
	}
}
