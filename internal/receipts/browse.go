package receipts

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/lealencar/lazydb/internal/config"
)

const (
	DefaultLimit = 20
	MaxLimit     = 100
)

var ErrNotFound = errors.New("report receipt not found")

type Filter struct {
	Term    string
	Formats []string
	Before  int64
	Limit   int
}

type Page struct {
	Receipts  []Entry `json:"receipts"`
	Truncated bool    `json:"truncated"`
}

type Entry struct {
	ID int64 `json:"id"`
	Details
	Files []File `json:"files"`
}

type File struct {
	Format string `json:"format"`
	Status string `json:"status"`
}

type Paths struct {
	ID    int64      `json:"id"`
	Files []Location `json:"files"`
}

type Location struct {
	File
	Path string `json:"path"`
}

func (r record) valid() bool {
	if r.Time.IsZero() || r.RowCount < 0 || r.Profile != "" && !config.ValidPublicName(r.Profile) ||
		r.Report != "" && !config.ValidReportName(r.Report) || len(r.Files) == 0 || len(r.Files) > 5 {
		return false
	}
	switch r.Target {
	case "direct", "demo", "saved":
	default:
		return false
	}
	m := r.Metadata
	if m.Scope != "query_result" || m.MaskedColumns == nil || m.OutputTruncated != r.Truncated ||
		r.Truncated && m.Completeness != "incomplete" || !r.Truncated && m.Completeness != "complete" {
		return false
	}
	for _, file := range r.Files {
		if !filepath.IsAbs(file.Path) || strings.ContainsRune(file.Path, 0) {
			return false
		}
		switch file.Format {
		case "csv", "pdf", "html", "xlsx", "parquet":
		default:
			return false
		}
	}
	return true
}

func (r record) matches(f Filter) bool {
	if f.Term != "" && !strings.Contains(strings.ToLower(r.Profile), f.Term) &&
		!strings.Contains(strings.ToLower(r.Report), f.Term) && !strings.Contains(r.Target, f.Term) {
		return false
	}
	for _, format := range f.Formats {
		if !slices.ContainsFunc(r.Files, func(ref reference) bool { return ref.Format == format }) {
			return false
		}
	}
	return true
}

func (ref reference) file() File {
	info, err := os.Lstat(ref.Path)
	status := "available"
	switch {
	case errors.Is(err, os.ErrNotExist):
		status = "missing"
	case err != nil:
		status = "unavailable"
	case !info.Mode().IsRegular(), info.Size() != ref.Size, info.ModTime().UnixNano() != ref.Modified, identity(info) != ref.Identity:
		status = "changed"
	}
	return File{ref.Format, status}
}

func decode(data []byte) (record, error) {
	var r record
	if len(data) > maxRecordBytes || json.Unmarshal(data, &r) != nil || !r.valid() {
		return record{}, errStore
	}
	return r, nil
}

// List checks only files on the requested page. Release the SQLite reader
// before touching potentially slow report volumes.
func List(ctx context.Context, f Filter) (Page, error) {
	if f.Limit < 1 || f.Limit > MaxLimit || f.Before < 0 {
		return Page{}, errStore
	}
	return list(ctx, f, nil)
}

// ForTarget reads the bounded history once, without touching any output
// volume. Direct connections and withheld profile names have no stable
// identity. A saved profile named "demo" is distinct from the built-in demo.
func ForTarget(ctx context.Context, profile string, demo bool) ([]Entry, error) {
	if profile == "" && !demo || profile != "" && !config.ValidPublicName(profile) {
		return nil, nil
	}
	page, err := list(ctx, Filter{Limit: MaxKeep}, func(d Details) bool {
		if profile != "" {
			return d.Target == "saved" && d.Profile == profile
		}
		return d.Target == "demo" && d.Profile == ""
	})
	return page.Receipts, err
}

func list(ctx context.Context, f Filter, scope func(Details) bool) (Page, error) {
	page := Page{Receipts: []Entry{}}
	db, err := open(ctx, false)
	if err != nil || db == nil {
		return page, err
	}
	defer db.Close()
	rows, err := db.QueryContext(ctx, `SELECT id, substr(data, 1, ?) FROM receipts
		WHERE ? = 0 OR id < ? ORDER BY id DESC LIMIT ?`, maxRecordBytes+1, f.Before, f.Before, MaxKeep)
	if err != nil {
		return Page{}, err
	}
	defer rows.Close()
	f.Term = strings.ToLower(f.Term)
	var refs [][]reference
	for rows.Next() {
		var id int64
		var data []byte
		if err := rows.Scan(&id, &data); err != nil {
			return Page{}, err
		}
		r, err := decode(data)
		if err != nil {
			return Page{}, err
		}
		if !r.matches(f) || scope != nil && !scope(r.Details) {
			continue
		}
		if len(page.Receipts) == f.Limit {
			page.Truncated = true
			break
		}
		entry := Entry{ID: id, Details: r.Details}
		if scope == nil {
			refs = append(refs, r.Files)
		} else {
			for _, ref := range r.Files {
				entry.Files = append(entry.Files, File{Format: ref.Format})
			}
		}
		page.Receipts = append(page.Receipts, entry)
	}
	if err := rows.Close(); err != nil {
		return Page{}, err
	}
	if err := rows.Err(); err != nil {
		return Page{}, err
	}
	for i, files := range refs {
		for _, ref := range files {
			if err := ctx.Err(); err != nil {
				return Page{}, err
			}
			page.Receipts[i].Files = append(page.Receipts[i].Files, ref.file())
		}
	}
	return page, ctx.Err()
}

// Reveal returns the recorded locations for one explicitly selected receipt.
// It never opens a report or searches the filesystem for a replacement.
func Reveal(ctx context.Context, id int64) (Paths, error) {
	return reveal(ctx, id, nil)
}

// Reveal rechecks the selected identity before looking up any file. Even
// replacing the entire history database can leave the same ID in use.
func (e Entry) Reveal(ctx context.Context) (Paths, error) {
	return reveal(ctx, e.ID, &e.Details)
}

func reveal(ctx context.Context, id int64, selected *Details) (Paths, error) {
	db, err := open(ctx, false)
	if err != nil {
		return Paths{}, err
	}
	if db == nil {
		return Paths{}, ErrNotFound
	}
	defer db.Close()
	var data []byte
	err = db.QueryRowContext(ctx, "SELECT substr(data, 1, ?) FROM receipts WHERE id = ?", maxRecordBytes+1, id).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return Paths{}, ErrNotFound
	}
	if err != nil {
		return Paths{}, err
	}
	r, err := decode(data)
	if err != nil {
		return Paths{}, err
	}
	if selected != nil && (selected.Target != r.Target || selected.Profile != r.Profile ||
		selected.Report != r.Report || !selected.Time.Equal(r.Time)) {
		return Paths{}, ErrNotFound
	}
	paths := Paths{ID: id}
	for _, ref := range r.Files {
		if err := ctx.Err(); err != nil {
			return Paths{}, err
		}
		paths.Files = append(paths.Files, Location{ref.file(), ref.Path})
	}
	return paths, ctx.Err()
}
