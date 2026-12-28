// Package bookmark stores explicitly saved SQL templates, never execution values.
package bookmark

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"

	"github.com/lealencar/lazydb/internal/privatedb"
	"github.com/lealencar/lazydb/internal/reporttemplate"
)

const maxEntries = 256

type Entry struct {
	Name, Folder, Description, SQL string
	id                             int64
}

func validLabel(s string) bool {
	return s != "" && s != "." && s != ".." && strings.TrimSpace(s) == s &&
		!strings.ContainsAny(s, `/\`) && utf8.ValidString(s) && utf8.RuneCountInString(s) <= 80 &&
		strings.IndexFunc(s, func(r rune) bool { return !unicode.IsPrint(r) }) < 0
}

func ValidateName(name string) error {
	if !validLabel(name) {
		return errors.New("Use 1–80 printable characters without slashes or outer spaces.")
	}
	return nil
}

func ValidateFolder(folder string) error {
	if folder == "" {
		return nil
	}
	if utf8.RuneCountInString(folder) > 160 {
		return errors.New("Use up to 160 characters for the whole folder path.")
	}
	for part := range strings.SplitSeq(folder, "/") {
		if !validLabel(part) {
			return errors.New("Separate folder names of 1–80 characters with /.")
		}
	}
	return nil
}

func (e Entry) Validate() error {
	if err := ValidateName(e.Name); err != nil {
		return err
	}
	if err := ValidateFolder(e.Folder); err != nil {
		return err
	}
	if !utf8.ValidString(e.Description) || utf8.RuneCountInString(e.Description) > 512 ||
		strings.IndexFunc(e.Description, func(r rune) bool { return !unicode.IsPrint(r) }) >= 0 {
		return errors.New("Use a single line of up to 512 printable characters.")
	}
	_, err := Template(e.SQL)
	return err
}

func Template(query string) (*reporttemplate.Template, error) {
	if len(query) > 64<<10 {
		return nil, errors.New("Bookmark SQL exceeds 64 KiB.")
	}
	return reporttemplate.Parse("", query)
}

// Store takes an opaque profile fingerprint. Neither profile names nor
// connection strings are needed in the file.
type Store struct {
	path, target string
}

func New(configPath, target string) Store {
	if configPath == "" || target == "" {
		return Store{}
	}
	return Store{filepath.Join(filepath.Dir(configPath), "bookmarks.db"), target}
}

var errPrivate = errors.New("Cannot access private bookmarks.db. Check the file and its permissions.")

func (s Store) open() (*sql.DB, error) {
	if s.path == "" {
		return nil, errPrivate
	}
	conn, err := privatedb.Open(s.path, `CREATE TABLE IF NOT EXISTS bookmarks (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		target TEXT NOT NULL,
		name_key TEXT NOT NULL,
		name TEXT NOT NULL,
		folder TEXT NOT NULL,
		description TEXT NOT NULL,
		query TEXT NOT NULL,
		UNIQUE (target, name_key)
	)`)
	if err != nil {
		return nil, errPrivate
	}
	return conn, nil
}

// Save is insert-only. Enforce both limits atomically across browser processes.
func (s Store) Save(ctx context.Context, e Entry) error {
	if err := e.Validate(); err != nil {
		return err
	}
	conn, err := s.open()
	if err != nil {
		return err
	}
	defer conn.Close()
	key := norm.NFC.String(cases.Fold().String(e.Name))
	result, err := conn.ExecContext(ctx, `INSERT INTO bookmarks(target, name_key, name, folder, description, query)
		SELECT ?, ?, ?, ?, ?, ? WHERE (SELECT COUNT(*) FROM bookmarks WHERE target = ?) < ?
		ON CONFLICT(target, name_key) DO NOTHING`, s.target, key, e.Name, e.Folder, e.Description, e.SQL, s.target, maxEntries)
	if err != nil {
		return errPrivate
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		var duplicate bool
		err := conn.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM bookmarks WHERE target = ? AND name_key = ?)", s.target, key).Scan(&duplicate)
		if err != nil {
			return errPrivate
		}
		if duplicate {
			return errors.New("Duplicate bookmark name. Choose a different name for this profile.")
		}
		return errors.New("Profile limit reached. Remove a bookmark to save another.")
	}
	return nil
}

func (s Store) List(ctx context.Context) ([]Entry, error) {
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
	rows, err := conn.QueryContext(ctx, `SELECT id, name, folder, description, query FROM bookmarks
		WHERE target = ? ORDER BY folder, name_key LIMIT ?`, s.target, maxEntries+1)
	if err != nil {
		return nil, errPrivate
	}
	defer rows.Close()
	var entries []Entry
	for rows.Next() {
		var e Entry
		if err := rows.Scan(&e.id, &e.Name, &e.Folder, &e.Description, &e.SQL); err != nil || e.Validate() != nil || len(entries) == maxEntries {
			return nil, errPrivate
		}
		entries = append(entries, e)
	}
	if rows.Err() != nil {
		return nil, errPrivate
	}
	return entries, nil
}

// Names omits SQL and descriptions. The opaque ID ties a later review to
// the selected bookmark even if another process reuses its display name.
func (s Store) Names(ctx context.Context) ([]Entry, error) {
	conn, err := privatedb.ReadOnly(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, errPrivate
	}
	defer conn.Close()
	rows, err := conn.QueryContext(ctx, `SELECT id, name, folder FROM bookmarks
		WHERE target = ? ORDER BY folder, name_key LIMIT ?`, s.target, maxEntries+1)
	if err != nil {
		return nil, errPrivate
	}
	defer rows.Close()
	var names []Entry
	for rows.Next() {
		var e Entry
		if rows.Scan(&e.id, &e.Name, &e.Folder) != nil || ValidateName(e.Name) != nil || ValidateFolder(e.Folder) != nil || len(names) == maxEntries {
			return nil, errPrivate
		}
		names = append(names, e)
	}
	if rows.Err() != nil {
		return nil, errPrivate
	}
	return names, nil
}

func (s Store) Load(ctx context.Context, name Entry) (Entry, error) {
	conn, err := privatedb.ReadOnly(s.path)
	if err != nil {
		return Entry{}, errPrivate
	}
	defer conn.Close()
	e := name
	err = conn.QueryRowContext(ctx, `SELECT description, query FROM bookmarks
		WHERE target = ? AND id = ? AND name = ? AND folder = ?`,
		s.target, name.id, name.Name, name.Folder).Scan(&e.Description, &e.SQL)
	if err != nil || e.Validate() != nil {
		return Entry{}, errPrivate
	}
	return e, nil
}

// Delete only the row reviewed, even if a second window reused the name.
func (s Store) Delete(ctx context.Context, e Entry) error {
	conn, err := s.open()
	if err != nil {
		return err
	}
	defer conn.Close()
	result, err := conn.ExecContext(ctx, "DELETE FROM bookmarks WHERE target = ? AND id = ?", s.target, e.id)
	if err != nil {
		return errPrivate
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		return errors.New("Bookmark no longer available.")
	}
	return nil
}
