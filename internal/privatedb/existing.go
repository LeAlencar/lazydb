package privatedb

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
)

// ReadExisting opens an optional local store without creating files or
// installing its schema. Apply the owning package's permission and link
// checks to the containing directory, database and any SQLite sidecars.
func ReadExisting(path string, private func(os.FileInfo) bool) (*sql.DB, error) {
	info, err := os.Lstat(filepath.Dir(path))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil || !info.IsDir() || !private(info) {
		return nil, os.ErrPermission
	}
	for _, suffix := range []string{"", "-journal", "-wal", "-shm"} {
		info, err := os.Lstat(path + suffix)
		if errors.Is(err, os.ErrNotExist) {
			if suffix == "" {
				return nil, nil
			}
			continue
		}
		if err != nil || !info.Mode().IsRegular() || !private(info) {
			return nil, os.ErrPermission
		}
	}
	return ReadOnly(path)
}
