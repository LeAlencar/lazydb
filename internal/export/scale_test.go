package export

import (
	"context"
	"encoding/csv"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
	"strconv"
	"testing"
	"time"
)

func TestStreamCSVScale(t *testing.T) {
	if os.Getenv("LAZYDB_BENCH_EXPORT") != "1" {
		// Exercise full batches and a one-row tail in the ordinary suite.
		measureStreamCSV(t, 513)
		return
	}
	// Keep the runtime's soft limit local to this serial measurement.
	if old := debug.SetMemoryLimit(-1); old > 64<<20 {
		debug.SetMemoryLimit(64 << 20)
		defer debug.SetMemoryLimit(old)
	}
	for _, n := range []int{10_000, 1_000_000} {
		t.Run(strconv.Itoa(n), func(t *testing.T) {
			measureStreamCSV(t, n)
		})
	}
}

func measureStreamCSV(t *testing.T, rows int) {
	t.Helper()
	// UNION ALL needs no duplicate tracking. The recursive step produces
	// just one successor, and nothing sorts or aggregates the series.
	const query = `WITH RECURSIVE seq(id) AS (
		VALUES(1) UNION ALL SELECT id+1 FROM seq WHERE id < ?
	) SELECT id, 'ok' AS state FROM seq`
	pool := demoBackend(t)
	path := filepath.Join(t.TempDir(), "rows.csv")
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()

	const heapBudget = 32 << 20
	var before, stats runtime.MemStats
	var peak uint64
	var last, batches, largest int
	opts := Options{CSV: path, Args: []any{rows}, Limit: rows, MaxBytes: 16 << 20}
	opts.Progress = func(n int) {
		if n <= last {
			t.Errorf("progress went from %d rows to %d", last, n)
			cancel()
		}
		largest = max(largest, n-last)
		last = n
		batches++
		runtime.ReadMemStats(&stats)
		peak = max(peak, stats.HeapAlloc)
		if peak > before.HeapAlloc+heapBudget {
			cancel()
		}
	}
	runtime.GC()
	runtime.ReadMemStats(&before)
	peak = before.HeapAlloc
	start := time.Now()
	summary, err := Report(ctx, pool, query, opts)
	elapsed := time.Since(start)
	runtime.ReadMemStats(&stats)
	peak = max(peak, stats.HeapAlloc)
	t.Logf("rows=%d batches=%d max_batch=%d elapsed=%s rows/s=%.0f heap_start_B=%d heap_peak_B=%d total_alloc_B=%d",
		summary.RowCount, batches, largest, elapsed, float64(summary.RowCount)/elapsed.Seconds(),
		before.HeapAlloc, peak, stats.TotalAlloc-before.TotalAlloc)
	if peak > before.HeapAlloc+heapBudget {
		t.Fatal("sampled heap growth exceeded the 32 MiB fixture budget")
	}
	if err != nil || summary.Truncated || summary.RowCount != rows || !slices.Equal(summary.Files, []string{path}) {
		t.Fatalf("expected %d rows, got %+v, err=%v", rows, summary, err)
	}
	if last != rows || batches < 2 || largest > 256 {
		t.Fatalf("unexpected stream progress: last=%d batches=%d largest=%d", last, batches, largest)
	}
	checkStreamCSV(t, path, rows)
}

// Independently count the on-disk records outside the measurement.
func checkStreamCSV(t *testing.T, path string, rows int) {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	r := csv.NewReader(f)
	r.ReuseRecord = true
	if header, err := r.Read(); err != nil || !slices.Equal(header, []string{"id", "state"}) {
		t.Fatalf("header=%q err=%v", header, err)
	}
	for i := 1; i <= rows; i++ {
		record, err := r.Read()
		if err != nil || record[0] != strconv.Itoa(i) || record[1] != "ok" {
			t.Fatalf("row %d: record=%q err=%v", i, record, err)
		}
	}
	if _, err := r.Read(); err != io.EOF {
		t.Fatalf("expected EOF after %d rows, got %v", rows, err)
	}
}
