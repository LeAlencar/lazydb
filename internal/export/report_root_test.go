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

func TestPendingReportLink(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	b := demoBackend(t)
	for _, mode := range []string{"replace", "truncate", "existing", "success"} {
		var pending PendingReport
		opts := Options{Root: root, CSV: "stage", Pending: &pending, Sync: true}
		if _, err := Report(t.Context(), b, "SELECT id FROM orders", opts); err != nil {
			t.Fatal(err)
		}
		switch mode {
		case "replace":
			err = root.Rename("stage", "original")
			if err == nil {
				err = root.WriteFile("stage", make([]byte, pending.Bytes), 0600)
			}
		case "truncate":
			err = root.WriteFile("stage", nil, 0600)
		case "existing":
			err = root.WriteFile(mode, []byte("unrelated"), 0600)
		}
		if err != nil {
			t.Fatal(err)
		}
		if err = pending.Link(mode); (err == nil) != (mode == "success") {
			t.Fatalf("unexpected publication for %s: %v", mode, err)
		}
		if err = pending.Discard(); mode == "replace" {
			if err == nil {
				t.Fatal("discard accepted replacement")
			}
			err = root.Remove("stage")
		}
		if err != nil {
			t.Fatal(err)
		}
		data, err := root.ReadFile(mode)
		switch mode {
		case "existing":
			if string(data) != "unrelated" {
				t.Fatal("overwrote existing file")
			}
		case "success":
			if int64(len(data)) != pending.Bytes {
				t.Fatal("incomplete published file")
			}
		default:
			if !errors.Is(err, os.ErrNotExist) {
				t.Fatal("invalid staging file was published")
			}
		}
	}
}
