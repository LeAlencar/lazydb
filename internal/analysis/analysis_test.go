package analysis

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/export"
)

const fixture = `{"extra":{"dsn":"discard","sql":"discard"},"rows":[["hidden","visible"]],"truncated":false,"columns":["a","b"],"file":"discard"}`

func isolatedStore(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, env := range []string{"HOME", "USERPROFILE", "APPDATA", "XDG_CONFIG_HOME"} {
		t.Setenv(env, dir)
	}
	path, err := config.Path()
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(filepath.Dir(path), dirName)
}

func capture(t *testing.T, ttl time.Duration) Metadata {
	t.Helper()
	mask, err := export.ParseMask([]string{"a"})
	if err != nil {
		t.Fatal(err)
	}
	meta, err := Save(t.Context(), strings.NewReader(fixture), mask, ttl)
	if err != nil {
		t.Fatal(err)
	}
	return meta
}

func TestAnalysisPrivateRecord(t *testing.T) {
	dir := isolatedStore(t)
	meta := capture(t, DefaultTTL)
	if meta.Truncated || meta.Completeness != "complete" || meta.RowCount != 1 || meta.ColumnCount != 2 {
		t.Fatal(meta)
	}
	r, err := load(t.Context(), meta.ID)
	if err != nil || bytes.Contains(r.Rows, []byte("discard")) || bytes.Contains(r.Rows, []byte("hidden")) ||
		!bytes.Contains(r.Rows, []byte("[REDACTED]")) {
		t.Fatal("unexpected persisted envelope", err)
	}
	for _, name := range []string{"", "results.key", "results.db"} {
		info, err := os.Lstat(filepath.Join(dir, name))
		if err != nil || !private(info) {
			t.Fatal("unsafe store", name, err)
		}
	}
	raw, err := os.ReadFile(filepath.Join(dir, "results.db"))
	if err != nil || bytes.Contains(raw, []byte("visible")) {
		t.Fatal("expected encrypted rows", err)
	}
	t.Run("different configuration root", func(t *testing.T) {
		isolatedStore(t)
		capture(t, DefaultTTL)
		if _, rows, err := Read(t.Context(), meta.ID); rows != nil || !errors.Is(err, errMissing) {
			t.Fatal(err)
		}
	})
	if err := os.Remove(filepath.Join(dir, "results.key")); err != nil {
		t.Fatal(err)
	}
	if _, rows, err := Read(t.Context(), meta.ID); rows != nil || !errors.Is(err, errRecord) {
		t.Fatal(err)
	}
	if _, err := Save(t.Context(), strings.NewReader(fixture), export.Mask{}, DefaultTTL); err == nil {
		t.Fatal("replaced key for active records")
	}
	if err := Delete(t.Context(), meta.ID); err != nil {
		t.Fatal(err)
	}
}

func TestAnalysisExpiry(t *testing.T) {
	isolatedStore(t)
	first := capture(t, time.Second)
	second := capture(t, time.Second)
	live := capture(t, MaxTTL)
	time.Sleep(time.Until(second.ExpiresAt))
	if _, rows, err := Read(t.Context(), first.ID); rows != nil || !errors.Is(err, errExpired) {
		t.Fatal(err)
	}
	if n, err := Prune(t.Context()); err != nil || n != 2 {
		t.Fatal(n, err)
	}
	if _, _, err := Read(t.Context(), first.ID); !errors.Is(err, errMissing) {
		t.Fatal(err)
	}
	if m, _, err := Read(t.Context(), live.ID); err != nil || m.ExpiresAt != live.ExpiresAt {
		t.Fatal(m, err)
	}
}

func TestAnalysisCorruptionAndInterruptedPublication(t *testing.T) {
	isolatedStore(t)
	ctx := t.Context()
	first, other := capture(t, DefaultTTL), capture(t, DefaultTTL)
	r, err := load(ctx, other.ID)
	if err != nil || publish(ctx, first.ID, *r) == nil {
		t.Fatal("expected exclusive insert", err)
	}
	store, err := open(false, true)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	// Abort after the new row has been inserted. Both it and the earlier
	// cleanup must roll back, and the diagnostic must stay private.
	if _, err := store.Exec("UPDATE results SET expires=0 WHERE id=?", other.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Exec(`CREATE TRIGGER interrupt AFTER INSERT ON results
		BEGIN SELECT RAISE(ABORT, 'private failure'); END`); err != nil {
		t.Fatal(err)
	}
	if m, err := Save(ctx, strings.NewReader(fixture), export.Mask{}, DefaultTTL); m.ID != "" || !errors.Is(err, errStore) {
		t.Fatal(m, err)
	}
	var count int
	if err := store.QueryRow("SELECT count(*) FROM results").Scan(&count); err != nil || count != 2 {
		t.Fatal("partial transaction", count, err)
	}
	if _, err := store.Exec("DROP TRIGGER interrupt"); err != nil {
		t.Fatal(err)
	}
	if _, rows, err := Read(ctx, other.ID); rows != nil || !errors.Is(err, errRecord) {
		t.Fatal("modified expiry", err)
	}
	capture(t, DefaultTTL)
	if _, _, err := Read(ctx, other.ID); !errors.Is(err, errMissing) {
		t.Fatal("save did not prune", err)
	}
	for _, mutation := range []string{
		"UPDATE results SET (data, expires)=(SELECT data, expires FROM results WHERE id<>?1) WHERE id=?1",
		"UPDATE results SET data=x'01' WHERE id=?1",
		"UPDATE results SET data=zeroblob(5000000) WHERE id=?1",
	} {
		if _, err := store.Exec(mutation, first.ID); err != nil {
			t.Fatal(err)
		}
		if _, rows, err := Read(ctx, first.ID); rows != nil || !errors.Is(err, errRecord) {
			t.Fatal("accepted corrupted record", err)
		}
	}
}

func TestAnalysisLimitsAndConcurrentSaves(t *testing.T) {
	dir := isolatedStore(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Save(ctx, strings.NewReader(fixture), export.Mask{}, DefaultTTL); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	big := strings.Replace(fixture, "visible", strings.Repeat("x", MaxBytes), 1)
	if _, err := Save(t.Context(), strings.NewReader(big), export.Mask{}, DefaultTTL); err == nil {
		t.Fatal("accepted oversized result")
	}
	if _, err := os.Lstat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("failed validation created store")
	}
	var wg sync.WaitGroup
	ids := make(chan string, MaxResults)
	for range MaxResults {
		wg.Go(func() {
			meta, err := Save(t.Context(), strings.NewReader(fixture), export.Mask{}, DefaultTTL)
			if err != nil {
				t.Error(err)
				return
			}
			ids <- meta.ID
		})
	}
	wg.Wait()
	close(ids)
	if _, err := Save(t.Context(), strings.NewReader(fixture), export.Mask{}, DefaultTTL); err == nil {
		t.Fatal("accepted overflow")
	}
	seen := map[string]bool{}
	for id := range ids {
		_, rows, err := Read(t.Context(), id)
		if err != nil || seen[id] || rows.Rows[0][1] != "visible" {
			t.Fatal("missing or overwritten", err)
		}
		seen[id] = true
	}
	if len(seen) != MaxResults {
		t.Fatal(len(seen))
	}
}

func TestAnalysisUnsafeStore(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix modes and links")
	}
	for _, name := range []string{"..", ".", "results.db", "results.db-journal", "results.db-shm", "results.db-wal", "results.key", "hardlink", "mode"} {
		t.Run(name, func(t *testing.T) {
			dir := isolatedStore(t)
			meta := capture(t, DefaultTTL)
			switch name {
			case "mode":
				if err := os.Chmod(dir, 0755); err != nil {
					t.Fatal(err)
				}
			case "hardlink":
				if err := os.Link(filepath.Join(dir, "results.db"), filepath.Join(dir, "alias")); err != nil {
					t.Fatal(err)
				}
			default:
				path := filepath.Join(dir, name)
				if err := os.Rename(path, path+".original"); err != nil && !errors.Is(err, os.ErrNotExist) {
					t.Fatal(err)
				}
				if err := os.Symlink(path+".original", path); err != nil {
					t.Fatal(err)
				}
			}
			if _, rows, err := Read(t.Context(), meta.ID); err == nil || rows != nil {
				t.Fatal("unsafe read")
			}
			if _, err := Save(t.Context(), strings.NewReader(fixture), export.Mask{}, DefaultTTL); err == nil {
				t.Fatal("unsafe write")
			}
		})
	}
}
