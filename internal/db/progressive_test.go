package db

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestExecuteBatchesMatchesBuffered(t *testing.T) {
	b := streamDemo(t)
	for _, n := range []int{0, 1, 1 + interactiveBatchSize, 415, 1000, 1001, 1000000} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			stmt := streamSeries(n, `i, NULL AS n, 'NULL' AS n, '', '東京',
				CASE WHEN i=5 OR i=401 THEN x'FF' ELSE 'text' END,
				CASE WHEN i>10 THEN 42 END`)
			if n == 0 {
				stmt += " WHERE 0"
			}
			want, err := b.ExecuteQuery(t.Context(), stmt)
			if err != nil {
				t.Fatal(err)
			}
			var got *QueryResult
			tail, err := b.ExecuteBatches(t.Context(), stmt, func(r *QueryResult) error {
				if len(r.Rows) == 0 || len(r.Rows) > interactiveBatchSize || r.Truncated {
					t.Fatalf("invalid provisional batch: %s", r.Summary())
				}
				if got == nil {
					if len(r.Rows) != 1 || r.Numeric[6] {
						t.Fatalf("first batch: %s, numeric=%v", r.Summary(), r.Numeric)
					}
					got = r
				} else {
					got.AppendBatch(r)
				}
				return nil
			})
			if err != nil || len(tail.Rows) > interactiveBatchSize {
				t.Fatalf("tail: %v, %v", tail, err)
			}
			if got == nil {
				got = tail
			} else {
				got.AppendBatch(tail)
			}
			if !reflect.DeepEqual(got, want) || len(got.Rows) != min(n, 1000) || got.Truncated != (n > 1000) {
				t.Fatalf("streamed %s differs from buffered %s", got.Summary(), want.Summary())
			}
		})
	}
}

func TestExecuteBatchesStopsAtConsumer(t *testing.T) {
	b := streamDemo(t)
	// Reading the second row would mask the cancellation or consumer error.
	stmt := "SELECT 1 UNION ALL SELECT abs(-9223372036854775808)"
	for _, want := range []error{context.Canceled, io.ErrClosedPipe, nil} {
		ctx, cancel := context.WithCancel(t.Context())
		calls := 0
		_, err := b.ExecuteBatches(ctx, stmt, func(r *QueryResult) error {
			calls++
			if want == context.Canceled {
				cancel()
				return nil
			}
			return want
		})
		cancel()
		if calls != 1 || err == nil || (want != nil && !errors.Is(err, want)) ||
			(want == nil && !strings.Contains(err.Error(), "integer overflow")) {
			t.Fatalf("calls=%d err=%v want=%v", calls, err, want)
		}
	}
	if _, err := b.ExecuteBatches(t.Context(), "DELETE FROM orders", func(*QueryResult) error {
		t.Fatal("read-only execution emitted rows for a write")
		return nil
	}); err == nil {
		t.Fatal("demo accepted a write")
	}
}

func TestExecuteBatchesWriteOnce(t *testing.T) {
	ctx := t.Context()
	b, err := Open(ctx, sqliteFixture(t), false)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	var shown int
	emit := func(r *QueryResult) error {
		shown += len(r.Rows)
		return nil
	}
	create, err := b.ExecuteBatches(ctx, "CREATE TABLE log (i INTEGER)", emit)
	if err != nil || create.Command == "" || shown != 0 {
		t.Fatalf("create: %v, %v", create, err)
	}
	stmt := "INSERT INTO log " + streamSeries(1200, "i") + " RETURNING i"
	tail, err := b.ExecuteBatches(ctx, stmt, emit)
	if err != nil || shown == 0 || shown+len(tail.Rows) != 1000 || !tail.Truncated {
		t.Fatalf("returning: shown=%d tail=%v err=%v", shown, tail, err)
	}
	if n, err := b.CountRows(ctx, "main", "log"); err != nil || n != 1200 {
		t.Fatalf("inserted %d rows: %v", n, err)
	}
}

func TestExecuteBatchesPostgresDrain(t *testing.T) {
	dsn := os.Getenv("LAZYDB_TEST_DSN")
	if dsn == "" {
		t.Skip("set LAZYDB_TEST_DSN to run PostgreSQL tests")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	b, err := Open(ctx, dsn, false)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	var shown int
	emit := func(r *QueryResult) error {
		shown += len(r.Rows)
		return nil
	}
	tail, err := b.ExecuteBatches(ctx, "SELECT generate_series(1,1200)", emit)
	if err != nil || !tail.Truncated || tail.Command != "SELECT 1200" || shown+len(tail.Rows) != 1000 {
		t.Fatalf("command tag: shown=%d tail=%v err=%v", shown, tail, err)
	}
	// A writable connection must surface server errors beyond the lookahead.
	shown = 0
	_, err = b.ExecuteBatches(ctx, "SELECT 1 / (i - 1200) FROM generate_series(1,1200) i", emit)
	if err == nil || !strings.Contains(err.Error(), "22012") || shown == 0 {
		t.Fatalf("expected late PostgreSQL error, shown=%d err=%v", shown, err)
	}
}

func TestProgressiveFlush(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var sizes []int
		out := readOptions{limit: 1000, progress: func(r *QueryResult) error {
			sizes = append(sizes, len(r.Rows))
			return nil
		}}
		i := 0
		tail, err := out.scan(t.Context(), func() bool { return i < 5 }, &QueryResult{}, func(r *QueryResult) error {
			i++
			value := "small"
			switch i {
			case 3:
				time.Sleep(100 * time.Millisecond)
			case 4:
				value = strings.Repeat("x", streamBatchBytes)
			}
			r.Rows = append(r.Rows, []string{value})
			return nil
		})
		if err != nil || !reflect.DeepEqual(sizes, []int{1, 2, 1}) || len(tail.Rows) != 1 {
			t.Fatalf("sizes=%v tail=%v err=%v", sizes, tail, err)
		}
	})
}

func BenchmarkExecuteBatches(b *testing.B) {
	for _, n := range []int{1001, 1000000} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			pool := streamDemo(b)
			stmt := streamSeries(n, "i, NULL, '東京', 9007199254740993")
			var peak int
			b.ReportAllocs()
			for b.Loop() {
				count := 0
				tail, err := pool.ExecuteBatches(b.Context(), stmt, func(r *QueryResult) error {
					peak = max(peak, len(r.Rows))
					count += len(r.Rows)
					return nil
				})
				if err != nil || !tail.Truncated || count+len(tail.Rows) != 1000 {
					b.Fatal(count, err)
				}
			}
			b.ReportMetric(float64(peak), "max-rows/batch")
		})
	}
}
