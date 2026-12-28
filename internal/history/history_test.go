package history

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func expect(t *testing.T, s Store, term string, want ...Entry) {
	t.Helper()
	got, err := s.Search(term)
	check(t, err)
	if !slices.Equal(got, want) {
		t.Fatalf("Search(%q) = %#v, want %#v", term, got, want)
	}
}

func TestDisabledAndLazy(t *testing.T) {
	path := filepath.Join(t.TempDir(), "absent", "config.json")
	for _, s := range []Store{{}, New(path, ""), New("", "demo")} {
		check(t, s.Add("select 1"))
		check(t, s.Toggle("select 1"))
		check(t, s.Delete("select 1"))
		expect(t, s, "")
	}
	s := New(path, "demo")
	check(t, s.Add(" \t\n"))
	check(t, s.Add(strings.Repeat("é", maxQueryBytes/2+1)))
	if _, err := os.Stat(filepath.Dir(path)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unused history created a directory: %v", err)
	}
	full := strings.Repeat("é", maxQueryBytes/2)
	check(t, s.Add(full))
	expect(t, s, "", Entry{full, false})
}

func TestHistory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	a := New(path, "postgres://one@host/db")
	b := New(path, "postgres://two@host/db")
	const raw = "SELECT 'São Paulo', 'x''; DROP TABLE history; --'\nFROM customers  "
	const other = "SELECT 2"
	check(t, a.Add(raw))
	check(t, a.Add(other))
	check(t, b.Add(raw))
	expect(t, a, "", Entry{other, false}, Entry{raw, false})
	check(t, a.Add(raw))
	expect(t, a, "", Entry{raw, false}, Entry{other, false})
	check(t, a.Toggle(raw))
	check(t, a.Add(raw))
	check(t, a.Add(other))
	reopened := New(path, "postgres://one@host/db")
	expect(t, reopened, "", Entry{raw, true}, Entry{other, false})
	expect(t, reopened, "cStM", Entry{raw, true})
	expect(t, reopened, "SÃO", Entry{raw, true})
	expect(t, reopened, "no match")
	check(t, a.Toggle(raw))
	expect(t, reopened, "", Entry{other, false}, Entry{raw, false})
	check(t, a.Delete(raw))
	check(t, a.Toggle(raw))
	check(t, a.Delete(raw))
	expect(t, reopened, "", Entry{other, false})
	expect(t, b, "", Entry{raw, false})
}

func TestRelativeSQLitePaths(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	t.Chdir(t.TempDir())
	first := New(path, "sqlite:relative.db")
	t.Chdir(t.TempDir())
	second := New(path, "sqlite:relative.db")
	check(t, first.Add("select 1"))
	expect(t, second, "")
}

func TestBoundedByConnection(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	s := New(path, "one")
	other := New(path, "two")
	check(t, other.Add("select 0"))
	check(t, s.Add("favorite"))
	check(t, s.Toggle("favorite"))
	for i := range maxEntries + 1 {
		check(t, s.Add(fmt.Sprintf("select %d", i)))
	}
	got, err := s.Search("")
	check(t, err)
	if len(got) != maxEntries || got[0] != (Entry{"favorite", true}) ||
		got[1].Query != fmt.Sprintf("select %d", maxEntries) || got[maxEntries-1].Query != "select 2" {
		t.Fatalf("pruned history = %v", got)
	}
	expect(t, other, "", Entry{"select 0", false})
}

func TestConcurrentSessions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	const sessions = 8
	var wg sync.WaitGroup
	for i := range sessions {
		wg.Go(func() {
			s := New(path, "demo")
			for _, q := range []string{"select 1", fmt.Sprintf("select %d", i+2)} {
				if err := s.Add(q); err != nil {
					t.Error(err)
					return
				}
				if err := s.Toggle(q); err != nil {
					t.Error(err)
					return
				}
			}
			if _, err := s.Search("s"); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	got, err := New(path, "demo").Search("")
	check(t, err)
	if len(got) != sessions+1 || got[sessions] != (Entry{"select 1", false}) {
		t.Fatalf("lost concurrent updates: %v", got)
	}
	for _, entry := range got[:sessions] {
		if !entry.Favorite {
			t.Fatalf("missing favorite: %v", entry)
		}
	}
}

func TestPrivateStorage(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "settings #100%")
	path := filepath.Join(dir, "config.json")
	const dsn = "postgres://synthetic:password-marker@host.invalid/test?token=secret-marker"
	s := New(path, dsn)
	check(t, s.Add("SELECT 123"))
	files, err := os.ReadDir(dir)
	check(t, err)
	if len(files) != 1 || files[0].Name() != "history.db" {
		t.Fatalf("unexpected files: %v", files)
	}
	data, err := os.ReadFile(s.path)
	check(t, err)
	for _, token := range []string{"postgres", "synthetic", "password-marker", "host.invalid", "secret-marker"} {
		if bytes.Contains(data, []byte(token)) || strings.Contains(fmt.Sprint(s), token) {
			t.Fatalf("leaked connection detail %q", token)
		}
	}
	if runtime.GOOS == "windows" {
		return
	}
	for name, want := range map[string]os.FileMode{dir: 0o700, s.path: 0o600} {
		info, err := os.Stat(name)
		check(t, err)
		if info.Mode().Perm() != want {
			t.Fatalf("%s permissions = %o, want %o", name, info.Mode().Perm(), want)
		}
	}
	check(t, os.Chmod(s.path, 0o644))
	if err := s.Add("select 2"); err == nil {
		t.Fatal("wrote to a readable-by-others history file")
	}
	check(t, os.Chmod(s.path, 0o600))
	check(t, os.Rename(s.path, path))
	check(t, os.Symlink(path, s.path))
	if _, err := s.Search(""); err == nil {
		t.Fatal("followed a history symlink")
	}
}

func TestInvalidDatabase(t *testing.T) {
	const dsn = "postgres://user:password-marker@host.invalid/test"
	const query = "SELECT 'sensitive-marker'"
	s := New(filepath.Join(t.TempDir(), "config.json"), dsn)
	original := []byte("unrelated file")
	check(t, os.WriteFile(s.path, original, 0o600))
	_, searchErr := s.Search("")
	for _, err := range []error{searchErr, s.Add(query), s.Toggle(query), s.Delete(query)} {
		if err == nil || strings.Contains(err.Error(), "marker") {
			t.Fatalf("expected an error without connection or SQL details, got %v", err)
		}
	}
	data, err := os.ReadFile(s.path)
	check(t, err)
	if !bytes.Equal(data, original) {
		t.Fatal("overwrote an invalid database")
	}
}

func TestRecentOrderAndUnusedStore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "absent", "config.json")
	s := New(path, "one")
	if rows, err := s.Recent(t.Context()); err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
	if _, err := os.Stat(filepath.Dir(path)); !os.IsNotExist(err) {
		t.Fatal("browsing empty history created storage")
	}
	check(t, s.Add("older"))
	check(t, s.Toggle("older"))
	check(t, s.Add("latest"))
	check(t, New(path, "two").Add("unrelated"))
	rows, err := s.Recent(t.Context())
	check(t, err)
	if !slices.Equal(rows, []Entry{{"latest", false}, {"older", true}}) {
		t.Fatal(rows)
	}
	expect(t, s, "", Entry{"older", true}, Entry{"latest", false})
}
