// Command reportload is the measurement worker for scripts/bench-reports.sh.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lealencar/lazydb/internal/contract"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/export"
	"golang.org/x/sys/unix"
)

// A second execution would generate different tokens. Check them in lockstep
// across the two files without buffering the result or rerunning the query.
const query = `WITH RECURSIVE seq(id) AS (
	VALUES(1) UNION ALL SELECT id+1 FROM seq WHERE id < ?
) SELECT id, hex(randomblob(8)) AS token, 'private-' || id AS contact FROM seq`

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func workloadSize(args []string) (int, error) {
	if len(args) != 4 || args[0] != "--full" || !filepath.IsAbs(args[3]) {
		return 0, errors.New("use bash scripts/bench-reports.sh --full /absolute/scratch-directory")
	}
	phase := args[1]
	rows, err := strconv.Atoi(args[2])
	if err != nil || rows < 257 || rows > 1_000_000 ||
		(phase != "cancel" && phase != "export" && phase != "verify" && phase != "deliver") {
		return 0, errors.New("invalid report workload")
	}
	return rows, nil
}

func run(args []string) error {
	rows, err := workloadSize(args)
	if err != nil {
		return err
	}
	phase, dir := args[1], args[3]
	if err := limitWorker(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Second)
	defer cancel()
	if phase == "deliver" {
		return measureDelivery(ctx, dir, rows)
	}
	var elapsed time.Duration
	var m export.Manifest
	if phase == "verify" {
		m, elapsed, err = verify(ctx, dir, rows)
	} else {
		elapsed, err = produce(ctx, dir, rows, phase == "cancel")
	}
	if err != nil {
		return fmt.Errorf("%s: %w", phase, err)
	}
	if phase == "cancel" {
		fmt.Println("canceled after first batch, delivery directory empty")
		return nil
	}
	var usage unix.Rusage
	if err := unix.Getrusage(unix.RUSAGE_SELF, &usage); err != nil {
		return err
	}
	if phase == "export" {
		fmt.Printf("phase=export rows=%d elapsed=%s rows/s=%.0f peak_rss_KiB=%d\n",
			rows, elapsed, float64(rows)/elapsed.Seconds(), usage.Maxrss)
		return nil
	}
	info, err := os.Stat(filepath.Join(dir, "delivery.json"))
	if err != nil {
		return err
	}
	csv, html := m.Files[0].Size, m.Files[1].Size
	fmt.Printf("phase=verify rows=%d elapsed=%s MiB/s=%.1f peak_rss_KiB=%d\n",
		rows, elapsed, float64(csv+html)/(1<<20)/elapsed.Seconds(), usage.Maxrss)
	start := time.Now()
	if err := checkRows(ctx, dir, rows); err != nil {
		return err
	}
	fmt.Printf("checked_rows=%d csv_bytes=%d html_bytes=%d manifest_bytes=%d scan=%s\n",
		rows, csv, html, info.Size(), time.Since(start))
	return nil
}

func limitWorker() error {
	group, err := os.ReadFile("/proc/self/cgroup")
	if err != nil {
		return err
	}
	dir := strings.TrimPrefix(strings.TrimSpace(string(group)), "0::")
	for file, want := range map[string]string{"memory.max": "268435456", "memory.swap.max": "0"} {
		got, err := os.ReadFile(filepath.Join("/sys/fs/cgroup", dir, file))
		if err != nil || strings.TrimSpace(string(got)) != want {
			return errors.New("expected a 256 MiB cgroup memory limit with no swap")
		}
	}
	// Manifest reports cannot use Options.MaxBytes. Limit each file before
	// opening SQLite or reserving any document, manifest or ZIP.
	return unix.Setrlimit(unix.RLIMIT_FSIZE, &unix.Rlimit{Cur: 128 << 20, Max: 128 << 20})
}

func openReport(ctx context.Context, rows int) (db.Backend, export.Options, error) {
	rules, err := contract.Load("contract.json")
	if err != nil {
		return nil, export.Options{}, err
	}
	mask, err := export.ParseMask([]string{"contact"})
	if err != nil {
		return nil, export.Options{}, err
	}
	conn, err := db.Open(ctx, db.DemoDSN, true)
	return conn, export.Options{
		Mask: mask, Contract: rules, Args: []any{rows}, Limit: rows, RequireComplete: true,
	}, err
}

func produce(ctx context.Context, dir string, rows int, interrupt bool) (time.Duration, error) {
	conn, opts, err := openReport(ctx, rows)
	if err != nil {
		return 0, err
	}
	defer conn.Close()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	last, largest := 0, 0
	opts.CSV = filepath.Join(dir, "rows.csv")
	opts.HTML = filepath.Join(dir, "rows.html")
	opts.Manifest = filepath.Join(dir, "delivery.json")
	opts.Progress = func(n int) {
		largest = max(largest, n-last)
		last = n
		if interrupt {
			cancel()
		}
	}
	start := time.Now()
	s, err := export.Report(ctx, conn, query, opts)
	elapsed := time.Since(start)
	if interrupt {
		if !errors.Is(err, context.Canceled) || last <= 0 || last >= rows {
			return 0, fmt.Errorf("expected mid-report cancellation, wrote %d rows, got %v", last, err)
		}
		files, err := os.ReadDir(dir)
		if err != nil || len(files) != 0 {
			return 0, errors.New("canceled export did not leave an empty directory")
		}
		return elapsed, nil
	}
	if err != nil {
		return 0, err
	}
	if s.RowCount != rows || s.Truncated || last != rows || largest > 256 ||
		s.Metadata == nil || s.Metadata.Completeness != "complete" || !slices.Equal(s.Metadata.MaskedColumns, []int{2}) ||
		s.Manifest != opts.Manifest || !slices.Equal(s.Files, []string{opts.CSV, opts.HTML}) {
		return 0, errors.New("unexpected report receipt or batch progress")
	}
	return elapsed, nil
}

func verify(ctx context.Context, dir string, rows int) (export.Manifest, time.Duration, error) {
	start := time.Now()
	v, err := export.VerifyManifest(ctx, filepath.Join(dir, "delivery.json"), nil, []int{2})
	elapsed := time.Since(start)
	if err != nil {
		return export.Manifest{}, 0, err
	}
	m := v.Declared
	if !v.OK || m.RowCount != rows || m.ColumnCount != 3 || !slices.Equal(m.MaskedColumns, []int{2}) ||
		len(m.Files) != 2 || m.Files[0].Name != "rows.csv" || m.Files[0].Format != "csv" ||
		m.Files[1].Name != "rows.html" || m.Files[1].Format != "html" {
		return export.Manifest{}, 0, errors.New("delivery verification or metadata check failed")
	}
	return m, elapsed, nil
}
