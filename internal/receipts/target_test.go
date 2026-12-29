package receipts

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/lealencar/lazydb/internal/export"
)

func TestReportCenterForTarget(t *testing.T) {
	path, dir := fixture(t)
	if entries, err := ForTarget(t.Context(), "demo", false); err != nil || len(entries) != 0 {
		t.Fatal(entries, err)
	}
	if _, err := os.Stat(filepath.Dir(path)); !os.IsNotExist(err) {
		t.Fatal("browsing created history", err)
	}
	file := filepath.Join(dir, "private.csv")
	if err := os.WriteFile(file, nil, 0600); err != nil {
		t.Fatal(err)
	}
	for _, profile := range []string{"demo", "demo2", "Demo", "hidden/name", ""} {
		if err := save(t.Context(), file, profile, MaxKeep); err != nil {
			t.Fatal(err)
		}
	}
	result := export.Summary{Files: []string{file}, Metadata: &export.Metadata{
		Scope: "query_result", Completeness: "complete", MaskedColumns: []int{},
	}}
	if err := Save(t.Context(), MaxKeep, "", true, "", result, map[string]string{file: "csv"}, nil); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		profile string
		demo    bool
		id      int64
	}{{"demo", false, 1}, {"demo", true, 1}, {"", true, 6}, {"", false, 0}, {"hidden/name", false, 0}} {
		entries, err := ForTarget(t.Context(), tc.profile, tc.demo)
		if err != nil {
			t.Fatal(err)
		}
		if tc.id == 0 && len(entries) == 0 {
			continue
		}
		if len(entries) != 1 || entries[0].ID != tc.id || entries[0].Files[0] != (File{Format: "csv"}) {
			t.Fatalf("%+v: wrong scope or checked a private file: %+v", tc, entries)
		}
		e := entries[0]
		if p, err := e.Reveal(t.Context()); err != nil || p.Files[0].Status != "missing" {
			t.Fatal("explicit reveal missed file status", p, err)
		}
		e.Profile = "other"
		if _, err := e.Reveal(t.Context()); !errors.Is(err, ErrNotFound) {
			t.Fatal("disclosed paths after a profile change", err)
		}
	}
}
