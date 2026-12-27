package export

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestRootedReportBudget(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	b := demoBackend(t)
	opts := Options{Root: root, CSV: "rows.csv", HTML: "rows.html", Limit: 1}
	const sql = "SELECT id FROM orders ORDER BY id"
	result, err := Report(t.Context(), b, sql, opts)
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range result.Files {
		info, err := root.Stat(file)
		if err != nil {
			t.Fatal(err)
		}
		opts.MaxBytes += info.Size()
		if err := root.Remove(file); err != nil {
			t.Fatal(err)
		}
	}
	opts.MaxBytes--
	if failed, err := Report(t.Context(), b, sql, opts); err == nil || failed.Metadata != nil || len(failed.Files) != 0 {
		t.Fatal("expected byte budget failure without a receipt", failed, err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatal("left partial files after reaching size limit")
	}
	opts.MaxBytes++
	if exact, err := Report(t.Context(), b, sql, opts); err != nil || exact.Metadata == nil || exact.Metadata.MaxBytes != opts.MaxBytes {
		t.Fatal("unexpected byte budget in receipt", exact, err)
	}
	if _, err := Report(t.Context(), nil, sql, opts); !errors.Is(err, os.ErrExist) {
		t.Fatalf("existing file: %v", err)
	}
}

func TestPendingReportDiscard(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	var pending PendingReport
	opts := Options{Root: root, CSV: "rows.csv", HTML: "rows.html", Pending: &pending}
	summary, err := Report(t.Context(), demoBackend(t), "SELECT 1 AS n", opts)
	if err != nil {
		t.Fatal(err)
	}
	var size int64
	for _, name := range summary.Files {
		info, err := root.Stat(name)
		if err != nil {
			t.Fatal(err)
		}
		size += info.Size()
	}
	if size == 0 || size != pending.Bytes {
		t.Fatalf("counted %d bytes, want %d", pending.Bytes, size)
	}
	if err := root.Rename(opts.CSV, "original.csv"); err != nil {
		t.Fatal(err)
	}
	if err := root.WriteFile(opts.CSV, []byte("replacement"), 0600); err != nil {
		t.Fatal(err)
	}
	if pending.Discard() == nil {
		t.Fatal("missed replacement")
	}
	if data, err := root.ReadFile(opts.CSV); err != nil || string(data) != "replacement" {
		t.Fatal("discarded a replacement")
	}
	if _, err := root.Stat(opts.HTML); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("did not discard the other output")
	}
}

func TestRootedReportContainment(t *testing.T) {
	parent := t.TempDir()
	dir := filepath.Join(parent, "approved")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	b := demoBackend(t)
	const sql = "SELECT id FROM orders"
	for _, path := range []string{"../outside.csv", filepath.Join(parent, "outside.csv")} {
		if _, err := Report(t.Context(), b, sql, Options{Root: root, CSV: path}); err == nil {
			t.Fatal("accepted path outside root")
		}
	}
	if runtime.GOOS != "windows" {
		if err := os.Symlink(parent, filepath.Join(dir, "link")); err != nil {
			t.Fatal(err)
		}
		if _, err := Report(t.Context(), b, sql, Options{Root: root, CSV: "link/outside.csv"}); err == nil {
			t.Fatal("followed escaping symlink")
		}
		// Replace the directory pathname while the server holds the original.
		if err := os.Rename(dir, dir+"-old"); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(parent, dir); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	opts := Options{Root: root, CSV: "rows.csv", Progress: func(int) {
		if _, err := root.Stat("rows.csv"); err != nil {
			t.Error(err)
		}
		if _, err := os.Stat(filepath.Join(parent, "rows.csv")); !errors.Is(err, os.ErrNotExist) {
			t.Error("output redirected")
		}
		cancel()
	}}
	if _, err := Report(ctx, b, sql, opts); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation: %v", err)
	}
	if _, err := root.Stat("rows.csv"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("cancelled file remains")
	}
}
