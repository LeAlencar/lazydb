package bookmark

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestStoreRequiresExplicitSave(t *testing.T) {
	path := filepath.Join(t.TempDir(), "private ?# 東京", "config.json")
	a, b := New(path, "target-a"), New(path, "target-b")
	ctx := t.Context()
	if rows, err := a.List(ctx); err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
	e := Entry{Name: "São Paulo 東京", Folder: "Sales/地域", Description: "Total ✅", SQL: " SELECT {{v:int}}\n AS id; "}
	for _, invalid := range []Entry{
		{SQL: "SELECT 1"}, {Name: "bad/name", SQL: "SELECT 1"},
		{Name: "ok", Folder: "x/../y", SQL: "SELECT 1"},
		{Name: "ok", Description: "x\ny", SQL: "SELECT 1"},
		{Name: "ok", Description: strings.Repeat("界", 513), SQL: "SELECT 1"},
		{Name: "ok", SQL: " \n "}, {Name: "ok", SQL: "SELECT {{a:money}}"},
		{Name: "ok", SQL: "SELECT {{a:text}}, {{a:date}}"}, {Name: "ok", SQL: "SELECT {{a:text}}, ?"},
		{Name: "ok", SQL: strings.Repeat("x", 65537)},
	} {
		if a.Save(ctx, invalid) == nil {
			t.Fatal("accepted invalid bookmark")
		}
	}
	if _, err := os.Stat(filepath.Dir(path)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("browsing or invalid input created files")
	}
	if err := (Store{}).Save(ctx, e); err == nil {
		t.Fatal("unscoped write")
	}
	if err := a.Save(ctx, e); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(a.path)
	if err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
		t.Fatal("expected private file", err)
	}
	for _, name := range []string{e.Name, "SÃO PAULO 東京", "são paulo 東京"} {
		if err := a.Save(ctx, Entry{Name: name, Folder: "other", SQL: "SELECT 2"}); err == nil || !strings.Contains(err.Error(), "Duplicate") {
			t.Fatal("duplicate in a second folder", err)
		}
	}
	read := func(s Store) Entry {
		t.Helper()
		rows, err := s.List(ctx)
		if err != nil || len(rows) != 1 {
			t.Fatalf("list: %v, %v", rows, err)
		}
		return rows[0]
	}
	got := read(New(path, "target-a"))
	e.id = got.id
	if got != e || got.id == 0 {
		t.Fatal("changed bookmark during round trip", got)
	}
	if rows, err := b.List(ctx); err != nil || len(rows) != 0 {
		t.Fatal("shared across targets")
	}
	if b.Save(ctx, e) != nil || b.Delete(ctx, got) == nil || read(b).id == got.id {
		t.Fatal("profile isolation failed")
	}
	if a.Delete(ctx, got) != nil || a.Save(ctx, e) != nil || a.Delete(ctx, got) == nil || read(a).id == got.id {
		t.Fatal("stale delete removed a different bookmark")
	}
}

func TestLabelsAndPrivateFile(t *testing.T) {
	for _, name := range []string{"", " ", " leading", "trailing ", ".", "..", "x/y", "x\\y", "x\x1b", "a\u202eb", "\xff", strings.Repeat("界", 81)} {
		if ValidateName(name) == nil {
			t.Errorf("accepted name %q", name)
		}
	}
	for _, path := range []string{"/etc", "a//b", "a/.", "a/", strings.Repeat("x/", 85) + "y"} {
		if ValidateFolder(path) == nil {
			t.Errorf("accepted folder %q", path)
		}
	}
	if ValidateName(strings.Repeat("界", 80)) != nil || ValidateFolder("北/南") != nil {
		t.Fatal("rejected Unicode labels")
	}
	s := New(filepath.Join(t.TempDir(), "config.json"), "scope")
	check := func() {
		t.Helper()
		if _, err := s.List(t.Context()); err == nil {
			t.Fatal("read unsafe file")
		}
		if err := s.Save(t.Context(), Entry{Name: "one", SQL: "SELECT 1"}); err == nil {
			t.Fatal("wrote unsafe file")
		}
	}
	if runtime.GOOS != "windows" {
		if err := os.WriteFile(s.path, nil, 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(s.path, 0644); err != nil {
			t.Fatal(err)
		}
		check()
		if err := os.Remove(s.path); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(t.TempDir(), "missing"), s.path); err != nil {
			t.Fatal(err)
		}
		check()
	}
	s = New(filepath.Join(t.TempDir(), "config.json"), "scope")
	if err := os.WriteFile(s.path, []byte("invalid database"), 0600); err != nil {
		t.Fatal(err)
	}
	check()
}

func TestBookmarkNameDiscovery(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "new", "config.json")
	a, b := New(path, "A"), New(path, "B")
	if names, err := a.Names(ctx); err != nil || len(names) != 0 {
		t.Fatal(names, err)
	}
	if _, err := os.Stat(filepath.Dir(path)); !os.IsNotExist(err) {
		t.Fatal("discovery created files")
	}
	e := Entry{Name: "Totals", Folder: "東京", Description: "Private", SQL: "SELECT 1"}
	if a.Save(ctx, e) != nil || b.Save(ctx, e) != nil {
		t.Fatal("fixture")
	}
	names, err := a.Names(ctx)
	if err != nil || len(names) != 1 || names[0].Name != e.Name || names[0].Folder != e.Folder || names[0].SQL != "" || names[0].Description != "" {
		t.Fatal("wrong projection", names, err)
	}
	selected, err := a.Load(ctx, names[0])
	if err != nil || selected.SQL != e.SQL || selected.Description != e.Description {
		t.Fatal("missing review", err)
	}
	if _, err := b.Load(ctx, names[0]); err == nil {
		t.Fatal("crossed profile")
	}
	if a.Delete(ctx, selected) != nil || a.Save(ctx, e) != nil {
		t.Fatal("replace fixture")
	}
	if _, err := a.Load(ctx, names[0]); err == nil {
		t.Fatal("accepted stale name")
	}
}
