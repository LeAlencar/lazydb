//go:build darwin || linux

package testutil

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRealTempDirWithLinkedParent(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(root, "private", "var")
	if err := os.MkdirAll(target, 0700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "var")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", link)
	// A fresh subtest allocates its TempDir tree under the new TMPDIR.
	t.Run("fixture", func(t *testing.T) {
		dir := RealTempDir(t)
		rel, err := filepath.Rel(target, dir)
		if err != nil || !filepath.IsLocal(rel) || os.TempDir() != link {
			t.Fatalf("expected a physical path under the linked temporary root, got %q", dir)
		}
	})
}
