package mcpserver

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"time"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/errcode"
	"github.com/lealencar/lazydb/internal/export"
	"github.com/lealencar/lazydb/internal/privatedb"
)

// Expiry is part of the identifier. Pruning a record must never turn an
// expired request back into a new one. Never evict an unexpired reservation.
const (
	exportLifetime   = 24 * time.Hour
	exportCapacity   = 256
	maxExportRecord  = maxBytes + 1024
	errExportStore   = toolError("export record unavailable, reconcile with the operator before retrying")
	errExportUnknown = toolError("export outcome unknown, reconcile with the operator before retrying")
)

var exportID = regexp.MustCompile(`^[1-9][0-9]{9}-[0-9a-f]{32}$`)

func exportExpiry(id string) (time.Time, error) {
	if !exportID.MatchString(id) {
		return time.Time{}, errcode.InvalidInput.Wrap(toolError("use Unix seconds, a hyphen and 32 random lowercase hex digits as request_id"))
	}
	seconds, _ := strconv.ParseInt(id[:10], 10, 64)
	return time.Unix(seconds, 0).UTC().Add(exportLifetime), nil
}

// ExportOutcome is the operator's offline view. FileID is the generated
// basename for reconciling a partial export. Only Receipt can cross MCP.
type ExportOutcome struct {
	Status    string          `json:"status"`
	ExpiresAt time.Time       `json:"expires_at"`
	Tool      string          `json:"tool,omitempty"`
	FileID    string          `json:"file_id,omitempty"`
	Receipt   *export.Summary `json:"receipt,omitempty"`
}

type exportRecord struct {
	ExportOutcome
	Binding  string    `json:"binding"`
	Deadline time.Time `json:"deadline"`
}

// Never forward arbitrary stored strings, paths or metadata from disk.
func (r exportRecord) valid() bool {
	if r.Tool != "run_report" && r.Tool != SQLExportTool || !grantID.MatchString(r.FileID) ||
		len(r.Binding) != 64 || r.Deadline.IsZero() || r.ExpiresAt.IsZero() {
		return false
	}
	switch r.Status {
	case "in_progress", "failed", "indeterminate":
		return r.Receipt == nil
	case "completed":
	default:
		return false
	}
	s := r.Receipt
	if s == nil || s.Manifest != "" || s.Metadata == nil || len(s.Files) == 0 || len(s.Files) > 3 {
		return false
	}
	allowed := []string{r.FileID + ".csv", r.FileID + ".html", r.FileID + ".xlsx"}
	for _, file := range s.Files {
		i := slices.Index(allowed, file)
		if i < 0 {
			return false
		}
		allowed = allowed[i+1:]
	}
	m := s.Metadata
	for i, index := range m.MaskedColumns {
		if index < 0 || i > 0 && index <= m.MaskedColumns[i-1] {
			return false
		}
	}
	return m.Scope == "query_result" && m.InputTruncated == nil && len(m.MaskedColumns) > 0 &&
		s.RowCount >= 0 && s.RowCount <= m.Limit && m.Limit > 0 && m.Limit <= maxReportRows && m.MaxBytes > 0 && m.MaxBytes <= maxReportBytes &&
		m.OutputTruncated == s.Truncated && (s.Truncated && m.Completeness == "incomplete" || !s.Truncated && m.Completeness == "complete")
}

func exportDB(create bool) (*sql.DB, error) {
	path, err := config.Path()
	if err != nil {
		return nil, errExportStore
	}
	dir := filepath.Join(filepath.Dir(path), "mcp-exports")
	if create {
		if err := os.Mkdir(dir, 0700); err == nil {
			// A reservation cannot be durable if its parent entry is lost.
			parent, err := os.OpenRoot(filepath.Dir(path))
			if err != nil {
				return nil, errExportStore
			}
			defer parent.Close()
			if syncExportDir(parent) != nil {
				return nil, errExportStore
			}
		} else if !errors.Is(err, os.ErrExist) {
			return nil, errExportStore
		}
	}
	info, err := os.Lstat(dir)
	if !create && errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil || !info.IsDir() || !grantPrivate(info) {
		return nil, errExportStore
	}
	file := filepath.Join(dir, "requests.db")
	for _, suffix := range []string{"", "-journal", "-wal", "-shm"} {
		info, err := os.Lstat(file + suffix)
		if errors.Is(err, os.ErrNotExist) {
			if !create && suffix == "" {
				return nil, nil
			}
			continue
		}
		if err != nil || !info.Mode().IsRegular() || !grantPrivate(info) {
			return nil, errExportStore
		}
	}
	if !create {
		return privatedb.ReadOnly(file)
	}
	return privatedb.Open(file, `CREATE TABLE IF NOT EXISTS requests (
		id TEXT PRIMARY KEY, data BLOB NOT NULL
	)`)
}

func readExport(row *sql.Row, expiry time.Time) (exportRecord, error) {
	var raw []byte
	var r exportRecord
	if err := row.Scan(&raw); errors.Is(err, sql.ErrNoRows) {
		return exportRecord{ExportOutcome: ExportOutcome{Status: "unknown", ExpiresAt: expiry}}, nil
	} else if err != nil || len(raw) > maxExportRecord || json.Unmarshal(raw, &r) != nil || !r.valid() || !r.ExpiresAt.Equal(expiry) {
		return exportRecord{}, errExportStore
	}
	canonical, _ := json.Marshal(r)
	if !bytes.Equal(raw, canonical) {
		return exportRecord{}, errExportStore
	}
	// A process may have died anywhere between reservation and commit.
	// The deadline never grants another writer permission to take over.
	if r.Status == "in_progress" && !time.Now().Before(r.Deadline) {
		r.Status = "indeterminate"
	}
	return r, nil
}

const selectExport = "SELECT substr(data,1,?) FROM requests WHERE id=?"

func lookupExport(ctx context.Context, id string, expiry time.Time) (exportRecord, error) {
	if !time.Now().Before(expiry) {
		return exportRecord{ExportOutcome: ExportOutcome{Status: "expired", ExpiresAt: expiry}}, nil
	}
	db, err := exportDB(false)
	if err != nil {
		return exportRecord{}, errExportStore
	}
	if db == nil {
		return exportRecord{ExportOutcome: ExportOutcome{Status: "unknown", ExpiresAt: expiry}}, nil
	}
	defer db.Close()
	return readExport(db.QueryRowContext(ctx, selectExport, maxExportRecord+1, id), expiry)
}

// LookupExport never opens a profile, a provider or a report file.
func LookupExport(ctx context.Context, id string) (ExportOutcome, error) {
	expiry, err := exportExpiry(id)
	if err != nil {
		return ExportOutcome{}, err
	}
	record, err := lookupExport(ctx, id, expiry)
	return record.ExportOutcome, err
}

// Serialize admission, expiry and capacity across processes. No transaction
// stays open while waiting for an approval, running SQL or delivering a reply.
func reserveExport(ctx context.Context, id string, expiry time.Time, tool, binding string) (exportRecord, bool, error) {
	db, err := exportDB(true)
	if err != nil {
		return exportRecord{}, false, errExportStore
	}
	defer db.Close()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return exportRecord{}, false, errExportStore
	}
	defer tx.Rollback()
	// The fixed-width timestamp prefix also orders IDs by expiry. Use the
	// key itself to prune, never a separately editable expiry column.
	cutoff := strconv.FormatInt(time.Now().Add(-exportLifetime).Unix(), 10)
	if _, err := tx.ExecContext(ctx, "DELETE FROM requests WHERE substr(id,1,10) <= ?", cutoff); err != nil {
		return exportRecord{}, false, errExportStore
	}
	prev, err := readExport(tx.QueryRowContext(ctx, selectExport, maxExportRecord+1, id), expiry)
	if err != nil || prev.Status != "unknown" {
		return prev, false, err
	}
	deadline, ok := ctx.Deadline()
	if !ok || !time.Now().Before(expiry) {
		return exportRecord{}, false, errExportUnknown
	}
	r := exportRecord{
		ExportOutcome: ExportOutcome{Status: "in_progress", Tool: tool, FileID: rand.Text(), ExpiresAt: expiry},
		Deadline:      deadline.UTC(), Binding: binding,
	}
	raw, _ := json.Marshal(r)
	res, err := tx.ExecContext(ctx, `INSERT INTO requests(id,data)
		SELECT ?,? WHERE (SELECT count(*) FROM requests) < ?`, id, raw, exportCapacity)
	if err != nil {
		return exportRecord{}, false, errExportStore
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 || tx.Commit() != nil {
		return exportRecord{}, false, errExportStore
	}
	return r, true, nil
}

// Only the exact original reservation (including its random file ID) can
// transition. Cleanup must still record a failure after request cancellation.
func (r exportRecord) finish(db *sql.DB, id, status string, receipt *export.Summary) error {
	before, _ := json.Marshal(r)
	r.Status, r.Receipt = status, receipt
	after, err := json.Marshal(r)
	if err != nil || len(after) > maxExportRecord || !r.valid() {
		return errExportStore
	}
	res, err := db.Exec("UPDATE requests SET data=? WHERE id=? AND data=?", after, id, before)
	if err != nil {
		return errExportStore
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return errExportStore
	}
	return nil
}
