package reporttemplate

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func versionDraft(t *testing.T) Draft {
	t.Helper()
	d, err := OpenDraft("orders")
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func versionHistory(t *testing.T) *History {
	t.Helper()
	h, err := OpenHistory("orders")
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func versionFixture(t *testing.T, sql string) string {
	t.Helper()
	dir := draftDirectory(t)
	if err := (Draft{Name: "orders", SQL: sql}).Save(t.Context()); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestTemplateVersionsRetentionAndRestore(t *testing.T) {
	dir := versionFixture(t, "SELECT 42")
	versions := filepath.Join(dir, versionDir)
	d := versionDraft(t)
	d.SQL = "SELECT 0"
	if err := d.Save(t.Context()); err != nil {
		t.Fatal(err)
	}
	if names, err := ListHistories(); err != nil || len(names) != 0 {
		t.Fatal(names, err)
	}
	if _, err := os.Stat(versions); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("created history without opt-in", err)
	}
	for i := 1; i <= MaxVersions+1; i++ {
		d = versionDraft(t)
		d.SQL = fmt.Sprintf("SELECT %d, {{n:int}}, {{when:date}}, {{n:int}}\r\n", i)
		if err := d.SaveVersion(t.Context()); err != nil {
			t.Fatal(err)
		}
		h := versionHistory(t)
		if h.Len() != min(i, MaxVersions) {
			t.Fatal("wrong retention at", i, h.Len())
		}
	}
	if names, err := ListHistories(); err != nil || !slices.Equal(names, []string{"orders"}) {
		t.Fatal(names, err)
	}
	if runtime.GOOS != "windows" {
		for path, want := range map[string]os.FileMode{versions: 0700, filepath.Join(versions, "orders.json"): 0600} {
			if info, err := os.Stat(path); err != nil || info.Mode().Perm() != want {
				t.Fatal("wrong history permissions", err)
			}
		}
	}
	h := versionHistory(t)
	oldest := h.Version(h.Len() - 1)
	if oldest.SQL != "SELECT 1, {{n:int}}, {{when:date}}, {{n:int}}\r\n" {
		t.Fatal("wrong oldest retained source")
	}
	before := versionDraft(t)
	if err := h.Restore(t.Context(), before, h.Len()-1, true); err != nil {
		t.Fatal(err)
	}
	if current := versionDraft(t); current.SQL != oldest.SQL {
		t.Fatal("lost exact bytes")
	}
	tpl, err := Load("orders")
	if err != nil {
		t.Fatal(err)
	}
	args, err := tpl.Args([]string{"when=2026-12-30", "n=42"})
	if err != nil || !slices.Equal(args, []any{int64(42), "2026-12-30", int64(42)}) {
		t.Fatal("lost typed bindings", err)
	}
	if err := h.Delete(t.Context()); !errors.Is(err, errStaleVersions) {
		t.Fatal("deleted an unreviewed history", err)
	}
	h = versionHistory(t)
	if h.Len() != MaxVersions || h.Version(0).SQL != before.SQL {
		t.Fatal("missing undo for restore")
	}
	if err := h.Delete(t.Context()); err != nil {
		t.Fatal(err)
	}
	if names, err := ListHistories(); err != nil || len(names) != 0 || versionDraft(t).SQL != oldest.SQL {
		t.Fatal("deletion changed active file", err)
	}
}

func TestTemplateVersionsConcurrentEditsAndMoves(t *testing.T) {
	dir := versionFixture(t, "SELECT 1")
	d := versionDraft(t)
	d.SQL = "SELECT 2"
	if err := d.SaveVersion(t.Context()); err != nil {
		t.Fatal(err)
	}
	h := versionHistory(t)
	current := versionDraft(t)
	path := filepath.Join(dir, "orders.sql")
	if err := os.WriteFile(path, []byte("SELECT 3"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, current.info.ModTime(), current.info.ModTime()); err != nil {
		t.Fatal(err)
	}
	if err := h.Restore(t.Context(), current, 0, true); !errors.Is(err, errChanged) {
		t.Fatal("overwrote stale source", err)
	}
	if versionDraft(t).SQL != "SELECT 3" || versionHistory(t).Len() != 1 {
		t.Fatal("stale review wrote files")
	}
	current = versionDraft(t)
	if err := os.Rename(path, filepath.Join(dir, "moved.sql")); err != nil {
		t.Fatal(err)
	}
	if err := h.Restore(t.Context(), current, 0, false); !errors.Is(err, errChanged) {
		t.Fatal("recreated moved template", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	if names, err := ListHistories(); err != nil || len(names) != 1 {
		t.Fatal("orphan hidden", err)
	}
	if err := h.Delete(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestTemplateVersionsChangedArchiveAndCancellation(t *testing.T) {
	dir := versionFixture(t, "SELECT 1")
	d := versionDraft(t)
	d.SQL = "SELECT 2"
	if err := d.SaveVersion(t.Context()); err != nil {
		t.Fatal(err)
	}
	h := versionHistory(t)
	current := versionDraft(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if !errors.Is(h.Restore(ctx, current, 0, true), context.Canceled) || !errors.Is(h.Delete(ctx), context.Canceled) {
		t.Fatal("ignored cancellation")
	}
	path := filepath.Join(dir, versionDir, "orders.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.ReplaceAll(string(raw), "SELECT 1", "SELECT 9")), 0600); err != nil {
		t.Fatal(err)
	}
	if err := h.Restore(t.Context(), current, 0, false); !errors.Is(err, errStaleVersions) {
		t.Fatal("accepted changed history", err)
	}
	if err := h.Delete(t.Context()); !errors.Is(err, errStaleVersions) {
		t.Fatal("deleted changed history", err)
	}
	if err := os.WriteFile(path, []byte("invalid-private-history"), 0600); err != nil {
		t.Fatal(err)
	}
	current.SQL = "SELECT 4"
	if err := current.SaveVersion(t.Context()); err == nil || strings.Contains(err.Error(), "private-history") {
		t.Fatal("ignored or disclosed corruption")
	}
	if versionDraft(t).SQL != "SELECT 2" {
		t.Fatal("archive failure replaced active source")
	}
}

func TestTemplateVersionsPrivatePathsAndCredentials(t *testing.T) {
	const sql = "SELECT 'postgres://demo:private-marker@localhost/db'"
	dir := versionFixture(t, sql)
	d := versionDraft(t)
	d.SQL = "SELECT 2"
	if err := d.SaveVersion(t.Context()); err == nil || strings.Contains(err.Error(), "private-marker") {
		t.Fatal("stored or disclosed credentials")
	}
	if versionDraft(t).SQL != sql {
		t.Fatal("changed source after rejecting history")
	}
	if err := d.Save(t.Context()); err != nil {
		t.Fatal(err)
	}
	d = versionDraft(t)
	d.SQL = "SELECT 3"
	if err := d.SaveVersion(t.Context()); err != nil {
		t.Fatal(err)
	}
	versions := filepath.Join(dir, versionDir)
	path := filepath.Join(versions, "orders.json")
	d = versionDraft(t)
	d.SQL = "SELECT 4"
	if runtime.GOOS != "windows" {
		for _, entry := range []struct {
			path string
			mode os.FileMode
		}{{versions, 0700}, {path, 0600}} {
			if err := os.Chmod(entry.path, entry.mode|0044); err != nil {
				t.Fatal(err)
			}
			if _, err := OpenHistory("orders"); err == nil || d.SaveVersion(t.Context()) == nil {
				t.Fatal("accepted public history")
			}
			if err := os.Chmod(entry.path, entry.mode); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := os.Rename(path, path+".bak"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path+".bak", path); err != nil {
		t.Skip("no symlink support", err)
	}
	if _, err := OpenHistory("orders"); err == nil || d.SaveVersion(t.Context()) == nil {
		t.Fatal("followed history link")
	}
	if err := os.Rename(versions, versions+".bak"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(versions+".bak", versions); err != nil {
		t.Fatal(err)
	}
	if _, err := ListHistories(); err == nil || d.SaveVersion(t.Context()) == nil || versionDraft(t).SQL != "SELECT 3" {
		t.Fatal("accepted linked directory or overwrote current SQL")
	}
}
