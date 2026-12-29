package plan

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/lealencar/lazydb/internal/db"
)

func TestEstimateOperatorsPostgres(t *testing.T) {
	const raw = `[{"Plan":{"Node Type":"Limit","Total Cost":1.20,"Plan Rows":1,"Plans":[
	  {"Node Type":"Join","Total Cost":500,"Plans":[
	    {"Node Type":"Scan A","Total Cost":250.00,"Plan Rows":9007199254740993,"Filter":"x > 9"},
	    {"Node Type":"Scan B","Total Cost":249.99,"Plan Rows":0}
	  ]}
	]}},{"Plan":{"Node Type":"Result"}}]`
	estimate := Estimate{Driver: "postgres", Plan: json.RawMessage(raw)}
	nodes, err := estimate.Operators(t.Context())
	if err != nil || len(nodes) != 5 || string(estimate.Plan) != raw {
		t.Fatalf("projection changed estimate or failed: %+v, %v", nodes, err)
	}
	for i, want := range []struct {
		parent, end int
		cost, rows  bool
	}{
		{-1, 4, false, false}, {0, 4, true, false},
		{1, 3, true, true}, {1, 4, false, false}, {-1, 5, false, false},
	} {
		got := nodes[i]
		if got.Parent != want.parent || got.End != want.end || got.HighCost != want.cost || got.HighRows != want.rows || got.Fields["Plans"] != nil {
			t.Errorf("node #%d = %+v, want %+v", i, got, want)
		}
	}
	if nodes[2].Cost != "250.00" || nodes[2].Rows != "9007199254740993" || nodes[2].Fields["Filter"] != "x > 9" ||
		nodes[3].Rows != "0" || nodes[4].Rows != "" || nodes[4].Cost != "" {
		t.Fatalf("missing or rounded metrics: %+v", nodes)
	}
}

func TestEstimateOperatorsSQLite(t *testing.T) {
	b := backend{driver: "sqlite", read: func(_ context.Context, sql string, limit int) (*db.QueryResult, error) {
		if sql != "EXPLAIN QUERY PLAN SELECT 1" || limit != maxLines {
			t.Fatalf("unexpected request %q, limit %d", sql, limit)
		}
		return &db.QueryResult{Truncated: true, Rows: [][]string{
			{"17", "3", "0", "SEARCH 東京 USING INDEX ix"},
			{"3", "0", "0", "SUBQUERY"},
			{"28", "0", "0", "SCAN São Paulo"},
		}}, nil
	}}
	estimate, err := InspectJSON(t.Context(), b, "SELECT 1")
	if err != nil || !estimate.Truncated {
		t.Fatal(estimate, err)
	}
	nodes, err := estimate.Operators(t.Context())
	if err != nil || len(nodes) != 3 || nodes[0].End != 2 || nodes[1].Parent != 0 || nodes[2].Parent != -1 ||
		nodes[1].Name != "SEARCH 東京 USING INDEX ix" || nodes[1].Fields["id"] != json.Number("17") {
		t.Fatalf("unexpected SQLite tree: %+v, %v", nodes, err)
	}
	for _, node := range nodes {
		if node.Cost != "" || node.Rows != "" || node.HighCost || node.HighRows {
			t.Fatalf("invented estimates: %+v", node)
		}
	}
}

func TestEstimateOperatorsMalformedAndCanceled(t *testing.T) {
	for _, raw := range []string{
		`[`, `[]`, `[null]`, `[{"Plan":{"Node Type":" "}}]`,
		`[{"Plan":{"Node Type":"Join","Plans":{}}}]`,
		`[{"Plan":{"Node Type":"Join","Plans":[null]}}]`,
		`[{"Plan":{"Node Type":"Join","Plans":[{"Node Type":3}]}}]`,
		`[{"Plan":{"Node Type":"Join","Plans":[{"Node Type":"Scan","Total Cost":"99"}]}}]`,
		`[{"Plan":{"Node Type":"Join","Plan Rows":-1}}]`,
		`[{"Plan":{"Node Type":"Join","Total Cost":1e999}}]`,
	} {
		e := Estimate{Driver: "postgres", Plan: json.RawMessage(raw)}
		if nodes, err := e.Operators(t.Context()); !errors.Is(err, errMalformed) || nodes != nil {
			t.Errorf("accepted %s: %+v, %v", raw, nodes, err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := (Estimate{}).Operators(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
