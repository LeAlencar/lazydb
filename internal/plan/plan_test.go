package plan

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lealencar/lazydb/internal/db"
)

type backend struct {
	db.Backend
	driver string
	read   func(context.Context, string, int) (*db.QueryResult, error)
}

func (b backend) Driver() string { return b.driver }

func (b backend) ReadQuery(ctx context.Context, query string, limit int) (*db.QueryResult, error) {
	return b.read(ctx, query, limit)
}

func TestInspectDemo(t *testing.T) {
	ctx := t.Context()
	b, err := db.Open(ctx, db.DemoDSN, true)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()

	lines, err := Inspect(ctx, b, db.DemoQuery)
	if err != nil || !strings.Contains(strings.Join(lines, "\n"), "orders") {
		t.Fatalf("demo plan = %q, %v", lines, err)
	}

	// Evaluating abs(min int64) would raise an integer overflow.
	lines, err = Inspect(ctx, b, `-- query with a correlated subquery
SELECT abs(-9223372036854775808), (SELECT sum(total) FROM orders
  WHERE orders.customer_id = c.customer_id)
FROM customers AS c; /* trailing comment */`)
	if err != nil {
		t.Fatal(err)
	}
	tree := strings.Join(lines, "\n")
	if !strings.Contains(tree, "SUBQUERY") || !strings.Contains(tree, "   └─ SEARCH orders") {
		t.Fatalf("missing nested index search:\n%s", tree)
	}

	if _, err := Inspect(ctx, b, "SELECT * FROM missing_table"); err == nil {
		t.Fatal("expected a planning error")
	}
	for _, sql := range []string{"VALUES (1), (2)", "WITH q AS (SELECT 1) SELECT * FROM q"} {
		if lines, err := Inspect(ctx, b, sql); err != nil || len(lines) == 0 {
			t.Errorf("plan for %q = %q, %v", sql, lines, err)
		}
	}
}

func TestInspectPostgres(t *testing.T) {
	dsn := os.Getenv("LAZYDB_TEST_DSN")
	if dsn == "" {
		t.Skip("set LAZYDB_TEST_DSN to run PostgreSQL tests")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	b, err := db.Open(ctx, dsn, true)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()

	// Executing this query would divide by zero on the first row.
	const sql = "SELECT 1 / (n - 1) FROM generate_series(1, 5) AS n ORDER BY n"
	lines, err := Inspect(ctx, b, sql)
	if err != nil {
		t.Fatal(err)
	}
	tree := strings.Join(lines, "\n")
	for _, part := range []string{"->", "cost=", "rows="} {
		if !strings.Contains(tree, part) {
			t.Errorf("missing %q in plan:\n%s", part, tree)
		}
	}
	estimate, err := InspectJSON(ctx, b, sql)
	if err != nil {
		t.Fatal(err)
	}
	nodes, err := estimate.Operators(ctx)
	if err != nil || len(nodes) < 2 || nodes[1].Parent != 0 || !nodes[0].HighCost || nodes[1].Rows == "" {
		t.Fatalf("unexpected interactive estimate: %+v, %v", nodes, err)
	}
}

func TestInspectReadOnlyAndDisplay(t *testing.T) {
	ctx := t.Context()
	const query = "WITH q AS (SELECT 'it''s; DELETE' AS x) SELECT x FROM q"
	for _, tc := range []struct {
		driver, prefix string
		rows           [][]string
		want           []string
	}{
		{
			"sqlite", "EXPLAIN QUERY PLAN ",
			[][]string{
				{"3", "0", "0", "COMPOUND QUERY"},
				{"7", "3", "0", "LEFT-MOST SUBQUERY"},
				{"8", "7", "0", "SCAN São Paulo\n東京"},
				{"10", "3", "0", "UNION ALL"},
				{"21", "0", "0", "SCAN \x1b[31m"},
			},
			[]string{
				"├─ COMPOUND QUERY",
				"│  ├─ LEFT-MOST SUBQUERY",
				"│  │  └─ SCAN São Paulo↵東京",
				"│  └─ UNION ALL",
				"└─ SCAN ␛[31m",
			},
		},
		{
			"postgres", "EXPLAIN (FORMAT TEXT, COSTS TRUE) ",
			[][]string{
				{"Limit  (cost=0.00..1.20 rows=1 width=15)"},
				{"  ->  Seq Scan on orders  (cost=0.00..1.20 rows=7 width=15)"},
				{"        Filter: (x = '\x1b[31m\t')"},
			},
			[]string{
				"Limit  (cost=0.00..1.20 rows=1 width=15)",
				"  ->  Seq Scan on orders  (cost=0.00..1.20 rows=7 width=15)",
				"        Filter: (x = '␛[31m⇥')",
			},
		},
	} {
		t.Run(tc.driver, func(t *testing.T) {
			original := slices.Clone(tc.rows[len(tc.rows)-1])
			b := backend{driver: tc.driver, read: func(got context.Context, sql string, limit int) (*db.QueryResult, error) {
				if got != ctx || sql != tc.prefix+query || limit != maxLines {
					t.Fatalf("unexpected request: %q, limit %d, same context %v", sql, limit, got == ctx)
				}
				return &db.QueryResult{Rows: tc.rows, Truncated: true}, nil
			}}
			got, err := Inspect(ctx, b, query+"; -- end")
			if err != nil || !slices.Equal(got, append(tc.want, "… plan truncated")) {
				t.Fatalf("got %q, %v", got, err)
			}
			if !slices.Equal(original, tc.rows[len(tc.rows)-1]) {
				t.Fatal("modified the raw plan cells")
			}
		})
	}
}

func TestInspectRefusesBeforeRead(t *testing.T) {
	b := backend{read: func(_ context.Context, sql string, _ int) (*db.QueryResult, error) {
		t.Fatalf("unexpected request: %q", sql)
		return nil, nil
	}}
	for _, driver := range []string{"mysql", "mariadb", "sqlserver", "oracle", "unknown"} {
		b.driver = driver
		if _, err := Inspect(t.Context(), b, "SELECT 1"); err == nil || !strings.Contains(err.Error(), driver) {
			t.Errorf("%s: expected unsupported driver error, got %v", driver, err)
		}
	}
	for _, driver := range []string{"sqlite", "postgres"} {
		b.driver = driver
		for _, sql := range []string{
			"", "-- no query", "/* incomplete", "SELECT '", "SELECT \x00", "SELECT \xff",
			"SELECT (1", "SELECT 1)", ";SELECT 1", "SELECT 1;;", "SELECT 1; SELECT 2",
			"SELECT ';' AS x; -- comment\nDELETE FROM orders", "SELECT 1; /* end */ VALUES (2)",
			"SELECT 1 /* ; */; /*", "SELECT 1 -- comment\n; PRAGMA query_only=OFF",
			"EXPLAIN ANALYZE SELECT 1", "/*comment*/ ANALYZE SELECT 1", "EXPLAIN QUERY PLAN SELECT 1",
			"PRAGMA user_version", "DROP TABLE orders", "UPDATE orders SET total=1", "SELECTED 1",
			"SELECT * INTO orders2 FROM orders", "SELECT * FROM orders FOR UPDATE",
			"SELECT * FROM orders FOR KEY /* x */ SHARE", "WITH q AS (SELECT 1)",
			"WITH x AS (DELETE FROM orders RETURNING *) SELECT * FROM x",
			"WITH x AS (SELECT 1) INSERT INTO orders SELECT * FROM x",
			"WITH x AS (SELECT 1) REPLACE INTO orders SELECT * FROM x",
			"WITH x AS (SELECT 1) MERGE INTO orders USING x ON false WHEN MATCHED THEN DELETE",
			"SELECT $1",
		} {
			if _, err := Inspect(t.Context(), b, sql); err == nil {
				t.Errorf("%s: allowed %q", driver, sql)
			}
		}
	}
}

func TestQueryDelimiters(t *testing.T) {
	for _, tc := range []struct {
		driver, sql string
	}{
		{"sqlite", "/* ; */ seLECT ';' AS [;], 2 AS `;`, 'b'';b' AS \"UPDATE\""},
		{"sqlite", "-- ;\rSELECT 0;\nVALUES (1), (2)"},
		{"sqlite", "WITH RECURSIVE x(n) AS (VALUES(1) UNION ALL SELECT n+1 FROM x WHERE n<3) SELECT n FROM x"},
		{"postgres", "/* outer /* nested */ ; */ SELECT $$;$$, $tag$' ; DELETE $tag$"},
		{"postgres", `SELECT E'it''s\'; bar' AS "INTO"`},
		{"postgres", "WITH q AS (SELECT 1) VALUES (';')"},
	} {
		got, err := singleQuery(tc.sql+"; /* ; */ -- ;", tc.driver)
		if err != nil || got != tc.sql {
			t.Errorf("%s: %q => %q, %v", tc.driver, tc.sql, got, err)
		}
	}
	for _, tc := range []struct {
		driver, sql string
	}{
		{"sqlite", "SELECT $name('); SELECT 2; -- '"},
		{"sqlite", "SELECT 1 /* outer /* inner */; SELECT 2; /* */"},
		{"sqlite", "SELECT [unterminated"},
		{"postgres", "SELECT $tag$unterminated"},
		{"postgres", "SELECT 1; -- comment\rSELECT 2"},
		{"postgres", "SELECT ARRAY[1]; SELECT ARRAY[2]"},
	} {
		if _, err := singleQuery(tc.sql, tc.driver); err == nil {
			t.Errorf("%s: allowed %q", tc.driver, tc.sql)
		}
	}
}

func TestInspectCancellationAndErrors(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	b := backend{driver: "sqlite", read: func(context.Context, string, int) (*db.QueryResult, error) {
		cancel()
		return nil, errors.New("interrupted")
	}}
	if _, err := Inspect(ctx, b, "SELECT 1"); !errors.Is(err, context.Canceled) {
		t.Fatalf("in-flight cancellation: %v", err)
	}
	b.read = nil
	if _, err := Inspect(ctx, b, "SELECT 1"); !errors.Is(err, context.Canceled) {
		t.Fatalf("pre-canceled query: %v", err)
	}
	for _, result := range []*db.QueryResult{
		nil, {}, {Rows: [][]string{{"short"}}},
		{Rows: [][]string{{"2", "0", "0", ""}}, Nulls: [][]bool{{false, false, false, true}}},
		{Rows: [][]string{{"2", "0", "0", "a"}, {"2", "2", "0", "b"}}},
		{Rows: [][]string{{"3", "4", "0", "a"}, {"4", "3", "0", "b"}}},
	} {
		b.read = func(context.Context, string, int) (*db.QueryResult, error) { return result, nil }
		if lines, err := Inspect(t.Context(), b, "SELECT 1"); err == nil || lines != nil {
			t.Fatalf("malformed result: %q, %v", lines, err)
		}
	}
}
