package tui

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/lealencar/lazydb/internal/render"
)

func TestLayoutStoreRoundTripAndCatalogChanges(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "config.json")
	store := newLayoutStore(configPath, "target", "catalog", "one.two", "Inventory")
	names := []string{"ID", "Kind", "支店"}
	order := []render.Column{{Index: 2, Width: 8}, {Index: 0, Hidden: true}, {Index: 1, Hidden: true}}
	layout, err := store.snapshot(names, order, 1)
	if err != nil || store.write(layout) != nil {
		t.Fatal("cannot write layout", err)
	}
	saved, err := store.read()
	if err != nil || !reflect.DeepEqual(saved, layout) {
		t.Fatal("cannot restore layout", err)
	}
	if got, pin := store.match(saved, names); !slices.Equal(got, order) || pin != 1 {
		t.Fatalf("lost a hidden pin or layout: %+v %d", got, pin)
	}
	for _, other := range []layoutStore{
		newLayoutStore(configPath, "target", "catalog", "one", "two.Inventory"),
		newLayoutStore(configPath, "target", "catalog", "one.two", "inventory"),
		newLayoutStore(configPath, "target", "other", "one.two", "Inventory"),
		newLayoutStore(configPath, "other", "catalog", "one.two", "Inventory"),
	} {
		if got, err := other.read(); got != nil || err != nil {
			t.Fatal("target, catalog or table key collision")
		}
	}
	got, pin := store.match(saved, []string{"New", "kind", "ID", "支店"})
	want := []render.Column{{Index: 3, Width: 8}, {Index: 2, Hidden: true}, {Index: 0}, {Index: 1}}
	if !slices.Equal(got, want) || pin != -1 {
		t.Fatalf("drift used positions or case-insensitive names: %+v %d", got, pin)
	}
	if got, _ := store.match(saved, []string{"ID"}); len(got) != 1 || got[0].Hidden {
		t.Fatal("removing all visible fields hid the entire table")
	}
	if got, pin := store.match(saved, []string{"ID", "ID"}); got != nil || pin >= 0 {
		t.Fatal("applied ambiguous names")
	}
	if _, err := store.snapshot([]string{"ID", "ID", "支店"}, order, -1); err == nil {
		t.Fatal("saved ambiguous names")
	}
}

func TestLayoutStorePrivateAtomicAndBounded(t *testing.T) {
	s := newLayoutStore(filepath.Join(t.TempDir(), "config.json"), "private-target", "db", "main", "Inventory")
	dir := filepath.Dir(s.path)
	if got, err := s.read(); got != nil || err != nil || s.write(nil) != nil {
		t.Fatal("missing layout should be a no-op")
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("reading or resetting a missing layout created state")
	}
	layout, err := s.snapshot([]string{"private-name"}, []render.Column{{Index: 0, Width: 9}}, 0)
	if err != nil || s.write(layout) != nil {
		t.Fatal("save failed", err)
	}
	info, err := os.Stat(s.path)
	if err != nil || s.write(layout) != nil {
		t.Fatal(err)
	}
	next, err := os.Stat(s.path)
	if err != nil || os.SameFile(info, next) {
		t.Fatal("layout was not replaced atomically")
	}
	if runtime.GOOS != "windows" {
		for path, private := range map[string]os.FileMode{dir: 0700, s.path: 0600} {
			if info, err := os.Stat(path); err != nil || info.Mode().Perm() != private {
				t.Fatal("non-private layout or directory")
			}
			if err := os.Chmod(path, private|0044); err != nil {
				t.Fatal(err)
			}
			if _, err := s.read(); err == nil || s.write(layout) == nil || s.write(nil) == nil {
				t.Fatal("accepted non-private state")
			}
			if err := os.Chmod(path, private); err != nil {
				t.Fatal(err)
			}
		}
		for _, target := range []string{s.path, dir} {
			link := target + "-link"
			if err := os.Symlink(target, link); err != nil {
				t.Fatal(err)
			}
			bad := layoutStore{strings.Replace(s.path, target, link, 1)}
			if _, err := bad.read(); err == nil || bad.write(layout) == nil || bad.write(nil) == nil {
				t.Fatal("followed symlink")
			}
		}
	}
	raw, err := os.ReadFile(s.path)
	if err != nil || bytes.Contains(raw, []byte("private")) {
		t.Fatal("persisted raw identifiers", err)
	}
	for _, bad := range []string{
		"{", string(raw) + "{}", strings.Replace(string(raw), `"version":1`, `"version":2`, 1),
		strings.Replace(string(raw), `"id"`, `"sql":"sensitive","id"`, 1),
		strings.Repeat(" ", maxLayoutBytes) + string(raw),
	} {
		if err := os.WriteFile(s.path, []byte(bad), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := s.read(); err == nil || s.write(layout) == nil {
			t.Fatal("accepted unreadable layout")
		}
		if data, err := os.ReadFile(s.path); err != nil || string(data) != bad {
			t.Fatal("failed save damaged prior state")
		}
	}
}
