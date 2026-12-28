package reporttemplate

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/lealencar/lazydb/internal/config"
)

func draftDirectory(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, key := range []string{"HOME", "APPDATA", "USERPROFILE", "XDG_CONFIG_HOME"} {
		t.Setenv(key, dir)
	}
	path, err := config.Path()
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(filepath.Dir(path), "reports")
}

func TestReportDraftPrivatePublication(t *testing.T) {
	dir := draftDirectory(t)
	const sql = "\ufeffSELECT '東京', {{day:date}}, {{n:int}}::int, {{day:date}}\r\n"
	create := Draft{Name: "Sales-1", SQL: sql}
	if err := create.Save(t.Context()); err != nil {
		t.Fatal(err)
	}
	if names, err := List(); err != nil || !slices.Equal(names, []string{"Sales-1"}) {
		t.Fatal(names, err)
	}
	loaded, err := Load(create.Name)
	if err != nil || len(loaded.Parameters) != 2 || loaded.Parameters[0].Name != "day" {
		t.Fatal("not discoverable by report describe", err)
	}
	path := filepath.Join(dir, "Sales-1.sql")
	old, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	parent, err := os.Stat(dir)
	if err != nil || runtime.GOOS != "windows" && (old.Mode().Perm() != 0600 || parent.Mode().Perm() != 0700) {
		t.Fatal("expected private file and directory", err)
	}
	create.SQL = "SELECT 42"
	if err := create.Save(t.Context()); !errors.Is(err, errDuplicate) {
		t.Fatal("duplicate creation", err)
	}
	d, err := OpenDraft(create.Name)
	if err != nil || d.SQL != sql || !d.Replacing() {
		t.Fatal("lost exact source", err)
	}
	d.SQL += "-- changed\r\n"
	if err := d.Save(t.Context()); err != nil {
		t.Fatal(err)
	}
	current, err := os.Stat(path)
	if err != nil || os.SameFile(old, current) || runtime.GOOS != "windows" && current.Mode().Perm() != 0600 {
		t.Fatal("expected private atomic replacement", err)
	}
	if err := d.Save(t.Context()); !errors.Is(err, errChanged) {
		t.Fatal("reused stale review", err)
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 1 {
		t.Fatal("staging file leaked", err)
	}
}

func TestReportDraftValidationAndCancellation(t *testing.T) {
	dir := draftDirectory(t)
	for _, name := range []string{"", ".", "..", "../private", "file.sql", "/tmp/name", `a\b`, " a", "a ", "東京", "-bad", strings.Repeat("a", 65)} {
		if _, err := OpenDraft(name); !errors.Is(err, errName) {
			t.Errorf("read accepted %q", name)
		}
		if err := (Draft{Name: name, SQL: "SELECT 1"}).Save(t.Context()); !errors.Is(err, errName) {
			t.Errorf("save accepted %q", name)
		}
	}
	for _, sql := range []string{"", "SELECT \x00", "SELECT \xff", "SELECT {{n:int}},{{n:text}}", "SELECT {{bad:float}}", "SELECT 1; SELECT 2", "DELETE FROM orders", "SELECT " + strings.Repeat("a", MaxBytes)} {
		if err := (Draft{Name: "invalid", SQL: sql}).Save(t.Context()); err == nil {
			t.Errorf("accepted invalid SQL, length %d", len(sql))
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := (Draft{Name: "orders", SQL: "SELECT 1"}).Save(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("unexpected filesystem change", err)
	}
}

func TestReportDraftRefusesUnsafePaths(t *testing.T) {
	dir := draftDirectory(t)
	if err := os.MkdirAll(filepath.Dir(dir), 0700); err != nil {
		t.Fatal(err)
	}
	target := t.TempDir()
	if err := os.Symlink(target, dir); err != nil {
		t.Skip("symlinks unavailable", err)
	}
	d := Draft{Name: "orders", SQL: "SELECT 1"}
	if err := d.Save(t.Context()); err == nil {
		t.Fatal("followed reports symlink")
	}
	if files, err := os.ReadDir(target); err != nil || len(files) != 0 {
		t.Fatal("wrote outside reports", err)
	}
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	if err := d.Save(t.Context()); err != nil {
		t.Fatal(err)
	}
	edit, err := OpenDraft(d.Name)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "orders.sql")
	outside := filepath.Join(target, "private.sql")
	if err := os.Rename(path, outside); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, path); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenDraft(d.Name); err == nil {
		t.Fatal("opened a symlink")
	}
	edit.SQL = "SELECT 2"
	if d.Save(t.Context()) == nil || edit.Save(t.Context()) == nil {
		t.Fatal("published over symlink")
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != d.SQL {
		t.Fatal("changed target", err)
	}
	if err := os.Mkdir(filepath.Join(dir, "blocked.sql"), 0700); err != nil {
		t.Fatal(err)
	}
	d.Name = "blocked"
	if _, err := OpenDraft(d.Name); err == nil || d.Save(t.Context()) == nil {
		t.Fatal("accepted non-regular template")
	}
}

func TestReportDraftConcurrentChanges(t *testing.T) {
	dir := draftDirectory(t)
	d := Draft{Name: "orders", SQL: "SELECT 1"}
	if err := d.Save(t.Context()); err != nil {
		t.Fatal(err)
	}
	edit, err := OpenDraft(d.Name)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "orders.sql")
	if err := os.WriteFile(path, []byte("SELECT 2"), 0600); err != nil {
		t.Fatal(err)
	}
	stamp := edit.info.ModTime()
	if err := os.Chtimes(path, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	edit.SQL = "SELECT 3"
	if err := edit.Save(t.Context()); !errors.Is(err, errChanged) {
		t.Fatal("same size and timestamp hid a change", err)
	}
	current, err := OpenDraft(d.Name)
	if err != nil || current.SQL != "SELECT 2" {
		t.Fatal("lost other writer's edit", err)
	}
	results := make(chan error, 2)
	for _, sql := range []string{"SELECT 4", "SELECT 5"} {
		copy := current
		copy.SQL = sql
		go func() { results <- copy.Save(t.Context()) }()
	}
	if first, second := <-results, <-results; (first == nil) == (second == nil) {
		t.Fatal("expected exactly one concurrent replacement", first, second)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := edit.Save(t.Context()); !errors.Is(err, errChanged) {
		t.Fatal("recreated removed template", err)
	}
	edit.Name = "copy"
	if edit.Replacing() || edit.Save(t.Context()) != nil {
		t.Fatal("could not recover stale edit under a new name")
	}
}
