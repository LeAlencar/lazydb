package receipts

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/export"
)

func fixture(t *testing.T) (string, string) {
	t.Helper()
	home := t.TempDir()
	for _, name := range []string{"XDG_CONFIG_HOME", "HOME", "APPDATA", "USERPROFILE"} {
		t.Setenv(name, home)
	}
	path, err := config.Path()
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(filepath.Dir(path), "report-history", "receipts.db"), t.TempDir()
}

func save(ctx context.Context, file, profile string, keep int) error {
	result := export.Summary{RowCount: 1, Files: []string{file}, Metadata: &export.Metadata{
		Scope: "query_result", Completeness: "complete", MaskedColumns: []int{},
	}}
	return Save(ctx, keep, profile, false, "orders", result, map[string]string{file: "csv"}, nil)
}

func TestConcurrentWritersAndRetention(t *testing.T) {
	path, dir := fixture(t)
	const writers = 12
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range writers {
		name := fmt.Sprintf("profile-%d", i)
		file := filepath.Join(dir, name)
		if err := os.WriteFile(file, []byte("sample"), 0600); err != nil {
			t.Fatal(err)
		}
		wg.Go(func() {
			<-start
			if err := save(t.Context(), file, name, writers); err != nil {
				t.Error(err)
			}
		})
	}
	close(start)
	wg.Wait()
	page, err := List(t.Context(), Filter{Limit: writers})
	if err != nil || page.Truncated || len(page.Receipts) != writers {
		t.Fatal("lost a concurrent receipt", err, len(page.Receipts))
	}
	seen := map[string]bool{}
	for i, entry := range page.Receipts {
		if entry.ID != int64(writers-i) || seen[entry.Profile] || entry.Files[0].Status != "available" {
			t.Fatal("incorrect order or duplicate receipt", entry)
		}
		seen[entry.Profile] = true
	}
	for _, name := range []string{path, filepath.Dir(path)} {
		info, err := os.Lstat(name)
		if err != nil || !private(info) {
			t.Fatal("history must be private", err)
		}
	}
	latest := page.Receipts[0]
	if err := save(t.Context(), filepath.Join(dir, latest.Profile), "new", 2); err != nil {
		t.Fatal(err)
	}
	page, err = List(t.Context(), Filter{Limit: writers})
	if err != nil || len(page.Receipts) != 2 || page.Receipts[1].ID != latest.ID || page.Receipts[0].Profile != "new" {
		t.Fatal("pruning failed", err, page)
	}
	if _, err := Reveal(t.Context(), 1); !errors.Is(err, ErrNotFound) {
		t.Fatal("pruned record still accessible")
	}
	if n, err := Clear(t.Context()); err != nil || n != 2 {
		t.Fatal(n, err)
	}
	for name := range seen {
		if data, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(data) != "sample" {
			t.Fatal("prune or clear changed a report file", err)
		}
	}
	if err := save(t.Context(), filepath.Join(dir, latest.Profile), "new", 2); err != nil {
		t.Fatal(err)
	}
	if _, err := Reveal(t.Context(), 1); !errors.Is(err, ErrNotFound) {
		t.Fatal("stale ID was reused")
	}
}

func TestCancellationAndPrivateReferences(t *testing.T) {
	path, dir := fixture(t)
	file := filepath.Join(dir, "report")
	if err := os.WriteFile(file, nil, 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := save(ctx, file, "reader", 1); !errors.Is(err, context.Canceled) {
		t.Fatal("cancelled write", err)
	}
	if _, err := os.Stat(filepath.Dir(path)); !os.IsNotExist(err) {
		t.Fatal("cancelled write created storage")
	}
	if err := save(t.Context(), file, "op://private/reference", 2); err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(path); err != nil || bytes.Contains(raw, []byte("private/reference")) {
		t.Fatal("unsafe profile stored", err)
	}
	if _, err := List(ctx, Filter{Limit: 1}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := Reveal(ctx, 1); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := Clear(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	page, err := List(t.Context(), Filter{Limit: 1})
	if err != nil || len(page.Receipts) != 1 || page.Receipts[0].Profile != "" || page.Receipts[0].Target != "saved" {
		t.Fatal("expected one saved receipt with withheld profile", err)
	}
}

func TestUnsafeStorage(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix ownership, modes and links")
	}
	path, dir := fixture(t)
	file := filepath.Join(dir, "report")
	if err := os.WriteFile(file, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := save(t.Context(), file, "reader", 1); err != nil {
		t.Fatal(err)
	}
	refused := func() {
		t.Helper()
		if err := save(t.Context(), file, "reader", 1); err == nil {
			t.Fatal("unsafe write")
		}
		if _, err := List(t.Context(), Filter{Limit: 2}); err == nil {
			t.Fatal("unsafe read")
		}
		if _, err := Clear(t.Context()); err == nil {
			t.Fatal("unsafe clear")
		}
	}
	for _, name := range []string{path, filepath.Dir(path)} {
		info, err := os.Stat(name)
		if err != nil || os.Chmod(name, 0755) != nil {
			t.Fatal("set unsafe permissions")
		}
		refused()
		if err := os.Chmod(name, info.Mode().Perm()); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Link(path, path+".link"); err != nil {
		t.Fatal(err)
	}
	refused()
	if err := os.Remove(path + ".link"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{path + "-journal", path, filepath.Dir(path)} {
		if name != path+"-journal" {
			if err := os.Rename(name, name+".original"); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Symlink(file, name); err != nil {
			t.Fatal(err)
		}
		refused()
	}
}

func TestSymlinkParentAndReplacement(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix symlink handling")
	}
	_, dir := fixture(t)
	t.Chdir(dir)
	if err := os.MkdirAll("actual/sub", 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("actual/sub", "link"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("actual/report", nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := save(t.Context(), "link/../report", "reader", 1); err != nil {
		t.Fatal(err)
	}
	paths, err := Reveal(t.Context(), 1)
	if err != nil || !filepath.IsAbs(paths.Files[0].Path) || filepath.Base(filepath.Dir(paths.Files[0].Path)) != "actual" || paths.Files[0].Status != "available" {
		t.Fatal("resolved wrong destination", err)
	}
	if err := os.Rename("actual/report", "actual/moved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("moved", "actual/report"); err != nil {
		t.Fatal(err)
	}
	paths, err = Reveal(t.Context(), 1)
	if err != nil || paths.Files[0].Status != "changed" {
		t.Fatal("followed replacement link", err)
	}
}
