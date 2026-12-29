package receipts

import (
	"context"
	"path/filepath"
	"time"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/privatedb"
)

// Outcome excludes private file references, column information and values.
type Outcome struct {
	ID              int64
	Time            time.Time
	Profile, Report string
	Truncated       bool
}

// Recent returns the newest retained outcomes, without checking the files
// on potentially remote volumes. An empty target is the offline overview.
// A saved profile must match exactly, never by substring or alias.
func Recent(ctx context.Context, target, profile string) ([]Outcome, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	saved := target == "saved" && profile != ""
	anonymous := (target == "" || target == "demo") && profile == ""
	if !saved && !anonymous {
		return nil, errStore
	}
	cfg, err := config.Path()
	if err != nil {
		return nil, err
	}
	file := filepath.Join(filepath.Dir(cfg), "report-history", "receipts.db")
	db, err := privatedb.ReadExisting(file, private)
	if err != nil || db == nil {
		return nil, err
	}
	defer db.Close()
	rows, err := db.QueryContext(ctx, `SELECT id, substr(data, 1, ?) FROM receipts
		ORDER BY id DESC LIMIT ?`, maxRecordBytes+1, MaxKeep)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var results []Outcome
	for rows.Next() {
		var id int64
		var data []byte
		if err := rows.Scan(&id, &data); err != nil {
			return nil, err
		}
		r, err := decode(data)
		if err != nil {
			return nil, err
		}
		if target != "" && (r.Target != target || r.Profile != profile) {
			continue
		}
		results = append(results, Outcome{id, r.Time, r.Profile, r.Report, r.Truncated})
		if len(results) == DefaultLimit {
			break
		}
	}
	return results, rows.Err()
}
