package history

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"github.com/lealencar/lazydb/internal/db"
)

func TestObjectFavoriteIdentity(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "settings #100%")
	path := filepath.Join(dir, "config.json")
	s := NewObjectStore(path, "client-a", "catalog")
	if rows, err := s.List(); err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("unused favorites created storage")
	}
	want := []db.TableInfo{
		{Schema: "A", Name: "Sales"},
		{Schema: "A", Name: "Sales", IsView: true},
		{Schema: "A", Name: "sales"},
		{Schema: "a", Name: "Sales"},
		{Schema: "a.b", Name: "c\n'東京"},
	}
	for _, object := range want {
		check(t, s.Set(object, true))
	}
	check(t, s.Set(want[0], true))
	for _, other := range []ObjectStore{
		NewObjectStore(path, "client-b", "catalog"),
		NewObjectStore(path, "client-a", "Catalog"),
	} {
		if rows, err := other.List(); err != nil || len(rows) != 0 {
			t.Fatal("shared favorites across targets", rows, err)
		}
	}
	reopened := NewObjectStore(path, "client-a", "catalog")
	if rows, err := reopened.List(); err != nil || !slices.Equal(rows, want) {
		t.Fatal("lost exact identifiers", rows, err)
	}
	check(t, s.Set(want[0], false))
	check(t, reopened.Set(want[0], false))
	if rows, err := s.List(); err != nil || !slices.Equal(rows, want[1:]) {
		t.Fatal("removal affected other favorites", rows, err)
	}
}

func TestPrivateObjectFavorites(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	s := NewObjectStore(path, "private-target", "catalog-marker")
	object := db.TableInfo{Schema: "main", Name: "Sales"}
	check(t, s.Set(object, true))
	data, err := os.ReadFile(s.path)
	check(t, err)
	if bytes.Contains(data, []byte("private-target")) || bytes.Contains(data, []byte("catalog-marker")) {
		t.Fatal("stored target or catalog text")
	}
	if runtime.GOOS == "windows" {
		return
	}
	info, err := os.Stat(s.path)
	check(t, err)
	if info.Mode().Perm() != 0600 {
		t.Fatalf("favorites.db permissions = %o", info.Mode().Perm())
	}
	reject := func() {
		t.Helper()
		if _, err := s.List(); err == nil || s.Set(object, false) == nil {
			t.Fatal("used unsafe favorites file")
		}
	}
	check(t, os.Chmod(s.path, 0644))
	reject()
	check(t, os.Chmod(s.path, 0600))
	check(t, os.Rename(s.path, path))
	check(t, os.Symlink(path, s.path))
	reject()
}
