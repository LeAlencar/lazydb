package receipts

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestHomeRecentReceiptsAreReadOnlyAndScoped(t *testing.T) {
	path, dir := fixture(t)
	if results, err := Recent(t.Context(), "", ""); err != nil || len(results) != 0 {
		t.Fatal(results, err)
	}
	if _, err := os.Stat(filepath.Dir(path)); !os.IsNotExist(err) {
		t.Fatal("overview created history")
	}
	file := filepath.Join(dir, "private-export")
	if err := os.WriteFile(file, nil, 0600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"North", "North live", "north", "North"} {
		if err := save(t.Context(), file, name, 10); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	results, err := Recent(t.Context(), "saved", "North")
	if err != nil || len(results) != 2 || results[0].ID != 4 || results[1].ID != 1 || results[0].Report != "orders" {
		t.Fatal(results, err)
	}
	if _, err := Recent(t.Context(), "saved", ""); err == nil {
		t.Fatal("unscoped saved profile")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Recent(ctx, "", ""); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := os.Mkdir(path+"-journal", 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := Recent(t.Context(), "", ""); err == nil {
		t.Fatal("unsafe receipt history accepted")
	}
}
