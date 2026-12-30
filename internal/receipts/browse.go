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
	Profile, Source, Verification string
	Term                          string
	Formats                       []string
	Before                        int64
	Limit                         int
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
		r.Report != "" && !config.ValidReportName(r.Report) {
		return false
	}
	switch r.Target {
	case "direct", "demo", "saved":
	default:
		return false
	}
	m := r.Metadata
	if m.MaskedColumns == nil || m.OutputTruncated != r.Truncated ||
		r.Truncated && m.Completeness != "incomplete" || !r.Truncated && m.Completeness != "complete" {
		return false
	}
	if r.Event != "" || len(r.Formats) > 0 {
		return r.validDelivery()
	}
	if m.Scope != "query_result" || r.Source != "cli" || r.Verification != "unchecked" || len(r.Files) == 0 || len(r.Files) > 5 {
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
	if f.Profile != "" && (r.Target != "saved" || r.Profile != f.Profile) ||
		f.Source != "" && r.Source != f.Source || f.Verification != "" && r.Verification != f.Verification {
		return false
	}
	if f.Term != "" && !strings.Contains(strings.ToLower(r.Profile), f.Term) &&
		!strings.Contains(strings.ToLower(r.Report), f.Term) && !strings.Contains(r.Target, f.Term) && !strings.Contains(r.Metadata.Scope, f.Term) {
		return false
	}
	for _, format := range f.Formats {
		if !slices.Contains(r.Formats, format) && !slices.ContainsFunc(r.Files, func(ref reference) bool { return ref.Format == format }) {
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
	// Records predating summaries were CLI file exports without verification.
	r := record{Details: Details{Source: "cli", Verification: "unchecked"}}
	r.RowCount = -1 // A missing count is not a measured zero.
	if len(data) > maxRecordBytes || json.Unmarshal(data, &r) != nil || !r.valid() {
		return record{}, errStore
	}
	return r, nil
}

// Scan one bounded snapshot in commit order, newest first. A visitor can
// stop early by returning false. Never inspect recorded paths here.
func scan(ctx context.Context, before int64, visit func(int64, record) bool) error {
	db, err := open(ctx, false)
	if err != nil || db == nil {
		return err
	}
	defer db.Close()
	rows, err := db.QueryContext(ctx, `SELECT id, substr(data, 1, ?) FROM receipts
		WHERE ? = 0 OR id < ? ORDER BY id DESC LIMIT ?`, maxRecordBytes+1, before, before, MaxKeep)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var data []byte
		if err := rows.Scan(&id, &data); err != nil {
			return err
		}
		r, err := decode(data)
		if err != nil {
			return err
		}
		if !visit(id, r) {
			break
		}
	}
	return errors.Join(rows.Close(), rows.Err(), ctx.Err())
}

// List checks only files on the requested page. Release the SQLite reader
// before touching potentially slow report volumes.
func List(ctx context.Context, f Filter) (Page, error) {
	page := Page{Receipts: []Entry{}}
	if f.Limit < 1 || f.Limit > MaxLimit || f.Before < 0 {
		return Page{}, errStore
	}
	f.Term = strings.ToLower(f.Term)
	var refs [][]reference
	err := scan(ctx, f.Before, func(id int64, r record) bool {
		if !r.matches(f) {
			return true
		}
		if len(page.Receipts) == f.Limit {
			page.Truncated = true
			return false
		}
		page.Receipts = append(page.Receipts, r.entry(id))
		refs = append(refs, r.Files)
		return true
	})
	if err != nil {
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

// ForTarget reads the bounded history once, without touching any output
// volume. Direct connections and withheld profile names have no stable
// identity. A saved profile named "demo" is distinct from the built-in demo.
func ForTarget(ctx context.Context, profile string, demo bool) ([]Entry, error) {
	if profile == "" && !demo || profile != "" && !config.ValidPublicName(profile) {
		return nil, nil
	}
	var entries []Entry
	err := scan(ctx, 0, func(id int64, r record) bool {
		if profile != "" {
			if r.Target != "saved" || r.Profile != profile {
				return true
			}
		} else if r.Target != "demo" || r.Profile != "" {
			return true
		}
		entry := r.entry(id)
		for _, ref := range r.Files {
			entry.Files = append(entry.Files, File{Format: ref.Format})
		}
		entries = append(entries, entry)
		return true
	})
	if err != nil {
		return nil, err
	}
	return entries, nil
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
	if len(r.Files) == 0 {
		return Paths{}, ErrNoPaths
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
