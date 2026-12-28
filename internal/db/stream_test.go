package db

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

func streamDemo(t testing.TB) Backend {
	t.Helper()
	b, err := Open(t.Context(), DemoDSN, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(b.Close)
	return b
}

func streamSeries(n int, columns string) string {
	return fmt.Sprintf(`WITH RECURSIVE series(i) AS (
		VALUES(1) UNION ALL SELECT i+1 FROM series WHERE i < %d
	) SELECT %s FROM series`, n, columns)
}

func TestStreamReadSQLite(t *testing.T) {
	b := streamDemo(t)
	for _, tc := range []struct{ rows, limit int }{
		{1, 1}, {2, 1}, {2, 3}, {streamBatchSize, 0},
		{streamBatchSize + 1, streamBatchSize}, {2 * streamBatchSize, 2 * streamBatchSize},
		{2*streamBatchSize + 3, streamBatchSize + 1}, {2*streamBatchSize + 3, 0},
	} {
		t.Run(fmt.Sprintf("rows=%d/limit=%d", tc.rows, tc.limit), func(t *testing.T) {
			statement := streamSeries(tc.rows, `i AS n, NULL AS v, '' AS v, 'NULL' AS v, '東京' AS v,
				CASE WHEN i % 3 = 0 THEN x'FF00' ELSE 'text' END AS payload`)
			var seen int
			truncated, err := StreamRead(t.Context(), b, statement, tc.limit, func(r *QueryResult) error {
				if !slices.Equal(r.Columns, []string{"n", "v", "v", "v", "v", "payload"}) ||
					!r.Numeric[0] || len(r.Rows) == 0 || len(r.Rows) > streamBatchSize {
					t.Fatalf("unexpected columns or batch size: %v, %d rows", r.Columns, len(r.Rows))
				}
				for i, row := range r.Rows {
					seen++
					payload := "text"
					if seen%3 == 0 {
						payload = "0xff00"
					}
					if !slices.Equal(row, []string{strconv.Itoa(seen), "", "", "NULL", "東京", payload}) ||
						!r.IsNull(i, 1) || r.IsNull(i, 2) || r.IsNull(i, 3) || r.IsBinary(i, 5) != (seen%3 == 0) {
						t.Fatalf("row %d: %q, nulls %v, binary %t", seen, row, r.Nulls[i], r.IsBinary(i, 5))
					}
				}
				return nil
			})
			want := tc.rows
			if tc.limit > 0 {
				want = min(want, tc.limit)
			}
			if err != nil || seen != want || truncated != (want < tc.rows) {
				t.Fatalf("received %d rows, truncated=%t, err=%v", seen, truncated, err)
			}
		})
	}
}

func TestStreamReadEmpty(t *testing.T) {
	b := streamDemo(t)
	calls := 0
	truncated, err := StreamRead(t.Context(), b, "SELECT id, status FROM orders WHERE 0", 0, func(r *QueryResult) error {
		calls++
		if !slices.Equal(r.Columns, []string{"id", "status"}) || len(r.Rows) != 0 {
			t.Fatalf("empty result: %+v", r)
		}
		return nil
	})
	if truncated || err != nil || calls != 1 {
		t.Fatalf("calls=%d truncated=%t err=%v", calls, truncated, err)
	}
	if _, err := StreamRead(t.Context(), b, "SELECT 1 WHERE 0", 0, func(*QueryResult) error {
		return io.ErrClosedPipe
	}); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("empty result consumer error: %v", err)
	}
}

func TestStreamReadWideRows(t *testing.T) {
	b := streamDemo(t)
	statement := streamSeries(2, fmt.Sprintf(
		"hex(zeroblob(%d)), CASE WHEN i=2 THEN 42 END", streamBatchBytes/2))
	var batches []*QueryResult
	truncated, err := StreamRead(t.Context(), b, statement, 0, func(r *QueryResult) error {
		batches = append(batches, r)
		return nil
	})
	if err != nil || truncated || len(batches) != 2 {
		t.Fatalf("batches=%d truncated=%t err=%v", len(batches), truncated, err)
	}
	for i, r := range batches {
		if len(r.Rows) != 1 || len(r.Rows[0][0]) != streamBatchBytes || r.Numeric[1] != (i == 1) {
			t.Fatalf("batch %d: rows=%d numeric=%v", i, len(r.Rows), r.Numeric)
		}
	}
}

func TestStreamReadStops(t *testing.T) {
	b := streamDemo(t)
	// The row after the first batch fails. A buffered implementation would
	// see the SQLite error before the consumer can cancel or fail.
	statement := streamSeries(streamBatchSize+1, fmt.Sprintf(
		"CASE WHEN i > %d THEN abs(-9223372036854775808) ELSE i END", streamBatchSize))
	for _, tc := range []struct {
		name string
		want error
	}{
		{"consumer", io.ErrClosedPipe},
		{"cancel", context.Canceled},
		{"database", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			calls := 0
			_, err := StreamRead(ctx, b, statement, 0, func(r *QueryResult) error {
				calls++
				if tc.want == context.Canceled {
					cancel()
					return nil
				}
				return tc.want
			})
			if calls != 1 || err == nil || (tc.want != nil && !errors.Is(err, tc.want)) ||
				(tc.want == nil && !strings.Contains(err.Error(), "integer overflow")) {
				t.Fatalf("calls=%d err=%v", calls, err)
			}
		})
	}

	// A limit only needs one more row. The later failure must stay unread.
	truncated, err := StreamRead(t.Context(), b, statement, streamBatchSize-1, func(*QueryResult) error { return nil })
	if err != nil || !truncated {
		t.Fatalf("lookahead: truncated=%t err=%v", truncated, err)
	}
}

func TestStreamReadGuards(t *testing.T) {
	ctx := t.Context()
	b, err := Open(ctx, sqliteFixture(t), false)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	unexpected := func(*QueryResult) error {
		t.Fatal("unexpected callback")
		return nil
	}
	for _, tc := range []struct {
		db        Backend
		statement string
	}{
		{b, "DELETE FROM child"},
		{b, "WITH c AS (SELECT 1) DELETE FROM child"},
		{b, "SELECT 1; SELECT 2"},
		{b, "PRAGMA query_only=0"},
		{&mysqlBackend{}, "SELECT 1 INTO OUTFILE 'file'"},
		{&mysqlBackend{}, "/*M! SELECT 1 */ SELECT 1"},
		{&sqlServer{}, "SELECT 1 INTO #scratch"},
		{&oracleBackend{}, "SELECT seq.nextval FROM dual"},
		{&oracleBackend{schema: "SYS"}, "SELECT 1 FROM dual"},
	} {
		if _, err := StreamRead(ctx, tc.db, tc.statement, 0, unexpected); err == nil {
			t.Errorf("accepted %q", tc.statement)
		}
		if _, err := ReadBatches(ctx, tc.db, tc.statement, nil, unexpected); err == nil {
			t.Errorf("bookmark accepted %q", tc.statement)
		}
	}
	if n, err := b.CountRows(ctx, "main", "child"); err != nil || n != 3 {
		t.Fatalf("after rejected statements: count=%d err=%v", n, err)
	}
	if _, err := StreamRead(ctx, b, "SELECT 1", -1, unexpected); err == nil {
		t.Error("accepted negative limit")
	}
	if _, err := StreamRead(ctx, b, "SELECT 1", 0, nil); err == nil {
		t.Error("accepted nil consumer")
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := StreamRead(cancelled, b, "SELECT 1", 0, unexpected); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled context: %v", err)
	}
}

func BenchmarkStreamRead(b *testing.B) {
	for _, n := range []int{1024, 32768} {
		b.Run(strconv.Itoa(n), func(b *testing.B) {
			db := streamDemo(b)
			stmt := streamSeries(n, "i, NULL, '東京', 9007199254740993")
			b.ReportAllocs()
			var peak int
			for b.Loop() {
				count := 0
				truncated, err := StreamRead(b.Context(), db, stmt, 0, func(r *QueryResult) error {
					peak = max(peak, len(r.Rows))
					count += len(r.Rows)
					return nil
				})
				if err != nil || truncated || count != n {
					b.Fatalf("rows=%d truncated=%t err=%v", count, truncated, err)
				}
			}
			b.ReportMetric(float64(peak), "max-rows/batch")
		})
	}
}

// Run the same constant SELECTs on SQLite and any opted-in test databases.
func TestStreamReadIntegration(t *testing.T) {
	for _, driver := range []string{"sqlite", "postgres", "mysql", "mariadb", "sqlserver", "oracle"} {
		t.Run(driver, func(t *testing.T) {
			dsn := DemoDSN
			if driver != "sqlite" {
				env := "LAZYDB_TEST_" + strings.ToUpper(driver) + "_DSN"
				if driver == "postgres" {
					env = "LAZYDB_TEST_DSN"
				}
				dsn = os.Getenv(env)
				if dsn == "" {
					t.Skip("set " + env + " to an isolated test database")
				}
			}
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			b, err := Open(ctx, dsn, true)
			if err != nil {
				t.Fatal(err)
			}
			defer b.Close()
			// Generate 3^6 rows without reading or creating any tables.
			from := ""
			if driver == "oracle" {
				from = " FROM SYS.DUAL"
			}
			three := "(SELECT 1 AS i" + from + " UNION ALL SELECT 2" + from + " UNION ALL SELECT 3" + from + ") "
			stmt := "SELECT a.i AS n, NULL AS n FROM " + three + "a"
			for _, alias := range []string{"b", "c", "d", "e", "f"} {
				stmt += " CROSS JOIN " + three + alias
			}
			t.Run("interactive", func(t *testing.T) {
				editor, err := Open(ctx, dsn, false)
				if err != nil {
					t.Fatal(err)
				}
				defer editor.Close()
				count := 0
				tail, err := editor.ExecuteBatches(ctx, stmt, func(r *QueryResult) error {
					if len(r.Rows) > interactiveBatchSize || !r.IsNull(0, 1) {
						t.Fatalf("invalid batch: %s", r.Summary())
					}
					count += len(r.Rows)
					return nil
				})
				if err != nil || count == 0 || count+len(tail.Rows) != 729 || tail.Truncated {
					t.Fatalf("interactive: emitted=%d tail=%v err=%v", count, tail, err)
				}

				// The browser connection allows writes. Bookmarks must still
				// take the read-only path and bind values with this driver.
				const text = "O'Brien, 東京 = 'x'; --"
				query := "SELECT " + BindMarker(driver, 1) + " AS label_a, " + BindMarker(driver, 2) + " AS amount" + from
				count = 0
				tail, err = ReadBatches(ctx, editor, query, []any{text, int64(-19)}, func(r *QueryResult) error {
					if len(r.Rows) != 1 || !slices.Equal(r.Rows[0], []string{text, "-19"}) {
						t.Fatalf("unexpected bound row: %v", r.Rows)
					}
					count++
					return nil
				})
				if err != nil || count != 1 || len(tail.Rows) != 0 || tail.Truncated {
					t.Fatalf("bookmark: batches=%d tail=%v err=%v", count, tail, err)
				}
			})
			// Interrupt a real cursor between batches and immediately read
			// again on this backend. With go-mssqldb v1.9.5, the next BEGIN
			// could race the cancelled transaction's rollback response.
			t.Run("cancel", func(t *testing.T) {
				request, stop := context.WithCancel(ctx)
				defer stop()
				seen := 0
				truncated, err := StreamRead(request, b, stmt, 0, func(r *QueryResult) error {
					seen += len(r.Rows)
					stop()
					return nil
				})
				if seen != streamBatchSize || truncated || !errors.Is(err, context.Canceled) {
					t.Fatalf("received %d rows, truncated=%t, error=%v", seen, truncated, err)
				}
			})
			for _, tc := range []struct{ limit, want int }{{0, 729}, {1, 1}, {729, 729}} {
				count, calls := 0, 0
				truncated, err := StreamRead(ctx, b, stmt, tc.limit, func(r *QueryResult) error {
					calls++
					if len(r.Columns) != 2 || !strings.EqualFold(r.Columns[0], "n") || r.Columns[0] != r.Columns[1] {
						t.Fatalf("labels: %q", r.Columns)
					}
					for i := range r.Rows {
						if !r.IsNull(i, 1) {
							t.Fatalf("missing NULL: %+v", r)
						}
						count++
					}
					return nil
				})
				if err != nil || count != tc.want || truncated != (tc.want < 729) || (count > streamBatchSize && calls < 2) {
					t.Fatalf("limit=%d rows=%d calls=%d truncated=%t err=%v", tc.limit, count, calls, truncated, err)
				}
			}
			if _, err := StreamRead(ctx, b, stmt+"; "+stmt, 0, func(*QueryResult) error {
				t.Fatal("ran multiple statements")
				return nil
			}); err == nil {
				t.Error("accepted multiple statements")
			}
		})
	}
}
