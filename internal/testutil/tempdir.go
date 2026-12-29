// Package testutil provides fixtures shared by lazydb tests.
package testutil

import (
	"path/filepath"
	"testing"
)

// RealTempDir creates a temporary directory for tests that require a path
// without symbolic links. Resolve the fixture root before adding any links
// under test. On macOS, the default TMPDIR often starts with /var.
func RealTempDir(t testing.TB) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}
