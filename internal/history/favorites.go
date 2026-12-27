package history

import (
	"crypto/sha256"
	"database/sql"
	"errors"
	"os"
	"path/filepath"

	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/privatedb"
)

// ObjectStore contains only explicitly starred catalog identifiers. It works
// even when saving SQL history is disabled.
type ObjectStore struct {
	path   string
	target [sha256.Size]byte
}

// The workspace fingerprint covers the profile, resolved target and SSH route.
// Include the catalog without recording its name (which may be a file name).
func NewObjectStore(configPath, workspace, catalog string) ObjectStore {
	if configPath == "" || workspace == "" {
		return ObjectStore{}
	}
	return ObjectStore{
		path:   filepath.Join(filepath.Dir(configPath), "favorites.db"),
		target: sha256.Sum256([]byte(workspace + "\x00" + catalog)),
	}
}

func (s ObjectStore) open() (*sql.DB, error) {
	if s.path == "" {
		return nil, errors.New("favorites unavailable")
	}
	return privatedb.Open(s.path, `CREATE TABLE IF NOT EXISTS objects (
		target BLOB NOT NULL,
		schema_name TEXT NOT NULL,
		object_name TEXT NOT NULL,
		is_view INTEGER NOT NULL,
		PRIMARY KEY(target, schema_name, object_name, is_view)
	) WITHOUT ROWID`)
}

func (s ObjectStore) List() ([]db.TableInfo, error) {
	// Merely opening a database or the palette must not create local files.
	if s.path != "" {
		if _, err := os.Lstat(s.path); errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
	}
	conn, err := s.open()
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	rows, err := conn.Query(`SELECT schema_name, object_name, is_view FROM objects
		WHERE target = ? ORDER BY schema_name, object_name, is_view`, s.target[:])
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var objects []db.TableInfo
	for rows.Next() {
		var object db.TableInfo
		if err := rows.Scan(&object.Schema, &object.Name, &object.IsView); err != nil {
			return nil, err
		}
		objects = append(objects, object)
	}
	return objects, rows.Err()
}

// Set is idempotent so removing a stale favorite in a second session can
// never recreate an object that the first session already removed.
func (s ObjectStore) Set(object db.TableInfo, favorite bool) error {
	conn, err := s.open()
	if err != nil {
		return err
	}
	defer conn.Close()
	stmt := `DELETE FROM objects WHERE target = ? AND schema_name = ? AND object_name = ? AND is_view = ?`
	if favorite {
		stmt = `INSERT INTO objects(target, schema_name, object_name, is_view) VALUES (?, ?, ?, ?) ON CONFLICT DO NOTHING`
	}
	_, err = conn.Exec(stmt, s.target[:], object.Schema, object.Name, object.IsView)
	return err
}
