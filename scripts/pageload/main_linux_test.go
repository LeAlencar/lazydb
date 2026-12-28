package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/rowdata"
	"github.com/lealencar/lazydb/internal/tui/components/tableview"
	"golang.org/x/sys/unix"
)

func TestSmallWorkloads(t *testing.T) {
	root := filepath.Join(t.TempDir(), "scratch ?#")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		source string
		size   int
	}{{"csv", rowdata.PageRows}, {"sqlite", tableview.PageSize}} {
		t.Run(tc.source, func(t *testing.T) {
			for _, rows := range []int{4 * tc.size, 4*tc.size + 1} {
				m, err := measure(t.Context(), root, tc.source, rows)
				if err != nil || m.bytes <= 0 || (tc.source == "csv" && m.bytes != csvSize(rows)) {
					t.Fatal(m, err)
				}
			}
			assertEmpty(t, root)
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			if _, err := measure(ctx, root, tc.source, 4*tc.size); !errors.Is(err, context.Canceled) {
				t.Fatal("expected cancellation during setup", err)
			}
			assertEmpty(t, root)
		})
	}
}

func assertEmpty(t *testing.T, dir string) {
	t.Helper()
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatal("fixture cleanup", entries, err)
	}
}

func TestNavigation(t *testing.T) {
	var m measurements
	var visited []int
	err := m.walk(t.Context(), time.Now(), 7, 0, func(ctx context.Context, page int) error {
		if ctx.Err() != nil {
			if page != 7 {
				t.Fatal("canceled wrong request")
			}
			return ctx.Err()
		}
		visited = append(visited, page)
		return nil
	})
	if err != nil || !slices.Equal(visited, []int{0, 1, 2, 1, 0, 7, 6, 7, 6, 7, 0}) {
		t.Fatal(visited, err)
	}
	if err := m.walk(t.Context(), time.Now(), 7, 0, func(context.Context, int) error { return nil }); err == nil {
		t.Fatal("missed ignored cancellation")
	}
	result := &db.QueryResult{Rows: [][]string{{"10000003", "ok"}, {"10000004", "ok"}}}
	if err := checkPage(result, 2, 2, 4, false); err != nil {
		t.Fatal(err)
	}
	result.Rows[1][0] = "10000003"
	if err := checkPage(result, 2, 2, 4, false); err == nil {
		t.Fatal("accepted duplicate boundary row")
	}
}

func TestLimits(t *testing.T) {
	if csvSize(csvRows) < 10<<30 || tableRows < 1_000_000 {
		t.Fatal("undersized full fixture")
	}
	for _, args := range [][]string{nil, {"csv", "/tmp"}, {"--full", "csv", "."}, {"--full", "unknown", "/tmp"}} {
		if err := run(args); err == nil {
			t.Fatal("accepted", args)
		}
	}
	// A regression in size validation must never start a large write in CI.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for source, limit := range map[string]int{"csv": csvRows, "sqlite": tableRows} {
		for _, rows := range []int{-1, 0, 1, limit + 1} {
			if _, err := measure(ctx, t.TempDir(), source, rows); err == nil || errors.Is(err, context.Canceled) {
				t.Fatal("accepted", source, rows)
			}
		}
	}
	budget := csvSize(csvRows)
	for _, tc := range []struct {
		fs, disk, memory int64
		ok               bool
	}{
		{unix.BTRFS_SUPER_MAGIC, budget + reserve, reserve, true},
		{unix.TMPFS_MAGIC, budget + reserve, reserve, false},
		{unix.RAMFS_MAGIC, budget + reserve, reserve, false},
		{unix.EXT4_SUPER_MAGIC, budget + reserve - 1, reserve, false},
		{unix.XFS_SUPER_MAGIC, budget + reserve, reserve - 1, false},
	} {
		if err := checkResources(tc.fs, tc.disk, tc.memory, budget); (err == nil) != tc.ok {
			t.Fatal(tc, err)
		}
	}
}
