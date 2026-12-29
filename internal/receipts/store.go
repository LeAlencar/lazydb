// Package receipts keeps opt-in local metadata for completed exports.
package receipts

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"
	"unicode/utf8"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/export"
	"github.com/lealencar/lazydb/internal/privatedb"
)

const (
	MaxKeep        = 1000
	maxRecordBytes = 64 << 10
)

var errStore = errors.New("invalid or unsafe report history")

// Keep private file references out of all listing types. The exporter computes
// the actual mask indexes after applying profile, preset and command masks.
type Details struct {
	Source       string          `json:"source"`
	Verification string          `json:"verification"`
	Time         time.Time       `json:"time"`
	Target       string          `json:"target"`
	Profile      string          `json:"profile,omitempty"`
	Report       string          `json:"report,omitempty"`
	RowCount     int             `json:"row_count"`
	Truncated    bool            `json:"truncated"`
	Metadata     export.Metadata `json:"metadata"`
}

type record struct {
	Details
	Files      []reference `json:"files,omitempty"`
	Formats    []string    `json:"formats,omitempty"`
	Event      string      `json:"event,omitempty"`
	Provenance *Provenance `json:"provenance,omitempty"`
}

type reference struct {
	Format   string `json:"format"`
	Path     string `json:"path"`
	Size     int64  `json:"size"`
	Modified int64  `json:"modified"`
	Identity string `json:"identity,omitempty"`
}

// Missing history is empty. Only an opted-in export may create the store.
// AUTOINCREMENT keeps a stale ID from revealing a later report after a clear.
func open(ctx context.Context, create bool) (*sql.DB, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	path, err := config.Path()
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(filepath.Dir(path), "report-history")
	if create {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return nil, err
		}
	}
	info, err := os.Lstat(dir)
	if !create && errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil || !info.IsDir() || !private(info) {
		return nil, errStore
	}
	file := filepath.Join(dir, "receipts.db")
	for _, suffix := range []string{"", "-journal", "-wal", "-shm"} {
		info, err := os.Lstat(file + suffix)
		if errors.Is(err, os.ErrNotExist) {
			if suffix == "" && !create {
				return nil, nil
			}
			continue
		}
		if err != nil || !info.Mode().IsRegular() || !private(info) {
			return nil, errStore
		}
	}
	return privatedb.Open(file, `CREATE TABLE IF NOT EXISTS receipts (
		id INTEGER PRIMARY KEY AUTOINCREMENT, data BLOB NOT NULL
	)`)
}

// Resolve existing links before cleaning "..". The original relative name
// may identify a different file when browsing from another directory.
func capture(path, format string) (reference, error) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return reference{}, errStore
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return reference{}, err
	}
	absolute, err := filepath.Abs(resolved)
	if err != nil || !utf8.ValidString(absolute) {
		return reference{}, errStore
	}
	current, err := os.Lstat(absolute)
	if err != nil || !os.SameFile(info, current) {
		return reference{}, errStore
	}
	return reference{format, absolute, info.Size(), info.ModTime().UnixNano(), identity(info)}, nil
}

// Save accepts only public source identifiers, a completed receipt and optional
// opaque trend tags. File formats are independent of the path suffix.
func Save(ctx context.Context, keep int, profile string, demo bool, report string, result export.Summary, formats map[string]string, provenance *Provenance) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if keep < 1 || keep > MaxKeep || result.Metadata == nil || len(result.Files) == 0 {
		return errStore
	}
	if provenance != nil && (!provenance.known() || !config.ValidPublicName(profile) || !config.ValidReportName(report)) {
		return errStore
	}
	r := record{Provenance: provenance, Details: Details{
		Time: time.Now().UTC(), Report: report, Target: "direct", Source: "cli", Verification: "unchecked",
		RowCount: result.RowCount, Truncated: result.Truncated, Metadata: *result.Metadata,
	}}
	if profile != "" {
		r.Target = "saved"
		if config.ValidPublicName(profile) {
			r.Profile = profile
		}
	} else if demo {
		r.Target = "demo"
	}
	for _, path := range result.Files {
		ref, err := capture(path, formats[path])
		if err != nil {
			return err
		}
		r.Files = append(r.Files, ref)
	}
	return r.save(ctx, keep)
}

func (r record) save(ctx context.Context, keep int) error {
	data, err := json.Marshal(r)
	if err != nil || len(data) > maxRecordBytes || !r.valid() {
		return errStore
	}
	db, err := open(ctx, true)
	if err != nil {
		return err
	}
	defer db.Close()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// One write statement serializes duplicate detection with insertion.
	// The bounded store needs no schema migration for legacy receipts.
	_, err = tx.ExecContext(ctx, `INSERT INTO receipts(data)
		SELECT ? WHERE ? = '' OR NOT EXISTS (
			SELECT 1 FROM receipts WHERE json_extract(CAST(data AS TEXT), '$.event') = ?
		)`, data, r.Event, r.Event)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM receipts WHERE id IN (
		SELECT id FROM receipts ORDER BY id DESC LIMIT -1 OFFSET ?
	)`, keep); err != nil {
		return err
	}
	return tx.Commit()
}

// Clear never decodes, stats or removes any recorded path.
func Clear(ctx context.Context) (int64, error) {
	db, err := open(ctx, false)
	if err != nil || db == nil {
		return 0, err
	}
	defer db.Close()
	result, err := db.ExecContext(ctx, "DELETE FROM receipts")
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}
