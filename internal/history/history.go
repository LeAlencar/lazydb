// Package history stores opt-in SQL editor history separately from user settings.
package history

import (
	"crypto/sha256"
	"database/sql"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/sahilm/fuzzy"
	_ "modernc.org/sqlite"
)

const (
	maxEntries    = 200
	maxQueryBytes = 16 * 1024
)

type Entry struct {
	Query    string
	Favorite bool
}

// Store is safe to copy between workspaces. Its zero value disables persistence.
type Store struct {
	path   string
	target [sha256.Size]byte
}

// New identifies the resolved connection without retaining the DSN. It does
// no database I/O. Only construct a store when the user opts in.
func New(configPath, dsn string) Store {
	if configPath == "" || strings.TrimSpace(dsn) == "" {
		return Store{}
	}
	// A relative SQLite file name can refer to different databases in two
	// sessions. Resolve it as the SQLite backend does before deriving the key.
	if scheme, name, ok := strings.Cut(dsn, ":"); ok && strings.EqualFold(scheme, "sqlite") {
		path, err := url.PathUnescape(strings.TrimPrefix(name, "//"))
		if err != nil || path == "" {
			return Store{}
		}
		if strings.HasPrefix(path, "/") && filepath.VolumeName(path[1:]) != "" {
			path = path[1:]
		}
		path, err = filepath.Abs(path)
		if err != nil {
			return Store{}
		}
		dsn = "sqlite:" + filepath.ToSlash(path)
	}
	return Store{
		path:   filepath.Join(filepath.Dir(configPath), "history.db"),
		target: sha256.Sum256([]byte(dsn)),
	}
}

// Pre-create the file privately. Never reopen an existing SQLite file through
// os.OpenFile, as closing that descriptor can release another session's locks.
func privateFile(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err == nil {
		return f.Close()
	}
	if !errors.Is(err, os.ErrExist) {
		return err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("expected a regular database file")
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		return errors.New(filepath.Base(path) + " must be private to its owner (mode 0600)")
	}
	return nil
}

func (s Store) open() (*sql.DB, error) {
	return openPrivate(s.path, `CREATE TABLE IF NOT EXISTS history (
		id INTEGER PRIMARY KEY,
		target BLOB NOT NULL,
		query TEXT NOT NULL,
		favorite INTEGER NOT NULL DEFAULT 0,
		UNIQUE (target, query)
	)`)
}

func openPrivate(file, schema string) (*sql.DB, error) {
	path, err := filepath.Abs(file)
	if err != nil {
		return nil, err
	}
	if err := privateFile(path); err != nil {
		return nil, err
	}
	name := filepath.ToSlash(path)
	if !strings.HasPrefix(name, "/") {
		name = "/" + name
	}
	options := url.Values{
		"mode":    {"rw"},
		"_pragma": {"busy_timeout(3000)", "secure_delete(ON)", "trusted_schema(OFF)"},
	}
	uri := url.URL{Scheme: "file", Path: name, RawQuery: options.Encode()}
	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	_, err = db.Exec(schema)
	if err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

// Add promotes an exact repeat without changing its favorite flag. Never
// truncate SQL, since a partial statement could be unsafe to execute.
func (s Store) Add(query string) error {
	if s.path == "" || len(query) > maxQueryBytes || strings.TrimSpace(query) == "" {
		return nil
	}
	db, err := s.open()
	if err != nil {
		return err
	}
	defer db.Close()
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// SQLite assigns a fresh rowid before checking the unique constraint.
	// Use that order instead of timestamps, even across concurrent writers.
	if _, err = tx.Exec(`INSERT INTO history(target, query) VALUES (?, ?)
		ON CONFLICT(target, query) DO UPDATE SET id = excluded.id`, s.target[:], query); err != nil {
		return err
	}
	if _, err = tx.Exec(`DELETE FROM history WHERE id IN (
		SELECT id FROM history WHERE target = ?
		ORDER BY favorite DESC, id DESC LIMIT -1 OFFSET ?
	)`, s.target[:], maxEntries); err != nil {
		return err
	}
	return tx.Commit()
}

// Search lists favorites first and newest first within each group. A fuzzy
// search ranks matches by score and retains that order for ties.
func (s Store) Search(term string) ([]Entry, error) {
	if s.path == "" {
		return nil, nil
	}
	db, err := s.open()
	if err != nil {
		return nil, err
	}
	defer db.Close()
	rows, err := db.Query(`SELECT query, favorite FROM history WHERE target = ?
		ORDER BY favorite DESC, id DESC LIMIT ?`, s.target[:], maxEntries)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var entries []Entry
	for rows.Next() {
		var entry Entry
		if err := rows.Scan(&entry.Query, &entry.Favorite); err != nil {
			return nil, err
		}
		entries = append(entries, entry)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if term = strings.TrimSpace(term); term == "" {
		return entries, nil
	}
	queries := make([]string, len(entries))
	for i, entry := range entries {
		queries[i] = entry.Query
	}
	var results []Entry
	for _, match := range fuzzy.Find(term, queries) {
		results = append(results, entries[match.Index])
	}
	return results, nil
}

// Toggle changes an existing favorite flag without reviving deleted entries.
func (s Store) Toggle(query string) error {
	return s.edit(`UPDATE history SET favorite = NOT favorite WHERE target = ? AND query = ?`, query)
}

// Unstar keeps the saved query even if a different session removed its star.
func (s Store) Unstar(query string) error {
	return s.edit(`UPDATE history SET favorite = 0 WHERE target = ? AND query = ?`, query)
}

func (s Store) Delete(query string) error {
	return s.edit(`DELETE FROM history WHERE target = ? AND query = ?`, query)
}

func (s Store) edit(statement, query string) error {
	if s.path == "" {
		return nil
	}
	db, err := s.open()
	if err != nil {
		return err
	}
	defer db.Close()
	_, err = db.Exec(statement, s.target[:], query)
	return err
}
