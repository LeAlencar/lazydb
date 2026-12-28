// Package activity shares short-lived MCP request metadata between local
// processes. Only the owner of a request holds its cancellation function.
package activity

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/privatedb"
)

const (
	stale       = 10 * time.Second
	retention   = 30 * time.Minute
	recentLimit = 50
	schema      = `
CREATE TABLE IF NOT EXISTS sessions(id TEXT PRIMARY KEY, seen INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS calls(
 id TEXT PRIMARY KEY, session TEXT NOT NULL, task TEXT NOT NULL,
 target TEXT NOT NULL, tool TEXT NOT NULL, grant_id TEXT NOT NULL,
 started INTEGER NOT NULL, expires INTEGER NOT NULL, ended INTEGER,
 status TEXT NOT NULL, requested INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS exports(
 call_id TEXT PRIMARY KEY, row_count INTEGER NOT NULL, file_count INTEGER NOT NULL,
 masked INTEGER NOT NULL, truncated INTEGER NOT NULL
);
CREATE TRIGGER IF NOT EXISTS prune_export AFTER DELETE ON calls
 BEGIN DELETE FROM exports WHERE call_id = OLD.id; END;`
)

var errStore = errors.New("private activity store unavailable")

// The same directory is used by the operator and by opted-in servers. SQLite
// may create a journal beside the database, so check the directory as well.
func open() (*sql.DB, error) {
	cfg, err := config.Path()
	if err != nil {
		return nil, errStore
	}
	dir := filepath.Join(filepath.Dir(cfg), "activity")
	if os.MkdirAll(dir, 0700) != nil {
		return nil, errStore
	}
	if info, err := os.Lstat(dir); err != nil || !info.IsDir() || !private(info) {
		return nil, errStore
	}
	path := filepath.Join(dir, "requests.db")
	info, err := os.Lstat(path)
	if !errors.Is(err, os.ErrNotExist) && (err != nil || !info.Mode().IsRegular() || !private(info)) {
		return nil, errStore
	}
	db, err := privatedb.Open(path, schema)
	if err != nil {
		return nil, errStore
	}
	return db, nil
}

// Reap abandoned requests without inventing a completion or cancellation.
// Even with no panel open, each publisher bounds the shared history.
func prune(tx *sql.Tx, now time.Time) error {
	if _, err := tx.Exec("DELETE FROM sessions WHERE seen < ?", now.Add(-stale).UnixMilli()); err != nil {
		return err
	}
	if _, err := tx.Exec("DELETE FROM calls WHERE ended IS NULL AND session NOT IN (SELECT id FROM sessions)"); err != nil {
		return err
	}
	_, err := tx.Exec(`DELETE FROM calls WHERE ended < ? OR id IN (
 SELECT id FROM calls WHERE ended IS NOT NULL ORDER BY ended DESC, rowid DESC LIMIT -1 OFFSET ?)`,
		now.Add(-retention).UnixMilli(), recentLimit)
	return err
}

type Record struct {
	ID, Session, Task, Target, Tool, GrantID, Status string
	Started, Expires, Ended                          time.Time
	Receipt                                          Receipt
}

// Receipt is absent when Files is zero. Never store names or paths.
type Receipt struct {
	Rows, Files, Masked int
	Truncated           bool
}

type Snapshot struct {
	Sessions                int
	Running, Review, Recent []Record
}

func Read() (Snapshot, error) {
	db, err := open()
	if err != nil {
		return Snapshot{}, errStore
	}
	defer db.Close()
	tx, err := db.Begin()
	if err != nil {
		return Snapshot{}, errStore
	}
	defer tx.Rollback()
	var s Snapshot
	if prune(tx, time.Now()) != nil || tx.QueryRow("SELECT count(*) FROM sessions").Scan(&s.Sessions) != nil {
		return Snapshot{}, errStore
	}
	rows, err := tx.Query(`SELECT id,session,task,target,tool,grant_id,started,expires,ended,status,requested,
 COALESCE(row_count,0),COALESCE(file_count,0),COALESCE(masked,0),COALESCE(truncated,0)
 FROM calls LEFT JOIN exports ON call_id=id ORDER BY ended DESC, started, id`)
	if err != nil {
		return Snapshot{}, errStore
	}
	defer rows.Close()
	for rows.Next() {
		var r Record
		var started, expires int64
		var ended sql.NullInt64
		var requested bool
		if rows.Scan(&r.ID, &r.Session, &r.Task, &r.Target, &r.Tool, &r.GrantID, &started, &expires, &ended, &r.Status, &requested,
			&r.Receipt.Rows, &r.Receipt.Files, &r.Receipt.Masked, &r.Receipt.Truncated) != nil {
			return Snapshot{}, errStore
		}
		r.Started = time.UnixMilli(started)
		if expires != 0 {
			r.Expires = time.UnixMilli(expires)
		}
		if ended.Valid {
			r.Ended = time.UnixMilli(ended.Int64)
			s.Recent = append(s.Recent, r)
			continue
		}
		if requested {
			r.Status = Requested
		}
		if r.Status == Review {
			s.Review = append(s.Review, r)
		} else {
			s.Running = append(s.Running, r)
		}
	}
	if rows.Err() != nil || tx.Commit() != nil {
		return Snapshot{}, errStore
	}
	return s, nil
}

// RequestCancel is conditional on the original live request. The owning
// process alone can acknowledge an outcome, including a racing success.
func RequestCancel(id string) error {
	db, err := open()
	if err != nil {
		return errStore
	}
	defer db.Close()
	res, err := db.Exec(`UPDATE calls SET requested=1 WHERE id=? AND ended IS NULL AND requested=0
 AND session IN (SELECT id FROM sessions WHERE seen >= ?)`, id, time.Now().Add(-stale).UnixMilli())
	if err != nil {
		return errStore
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return errors.New("request no longer available")
	}
	return nil
}

// Preserve operator requests when re-publishing a call. Readers see a
// complete batch or the previous snapshot, including during shutdown.
func syncRecords(owner string, changes []Record, beat, closing bool) ([]string, error) {
	db, err := open()
	if err != nil {
		return nil, err
	}
	defer db.Close()
	tx, err := db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	now := time.Now()
	if closing {
		_, err = tx.Exec("DELETE FROM sessions WHERE id=?", owner)
	} else if beat {
		_, err = tx.Exec("INSERT OR REPLACE INTO sessions VALUES(?,?)", owner, now.UnixMilli())
	}
	if err != nil {
		return nil, err
	}
	for _, r := range changes {
		var end any
		var expires int64
		if !r.Ended.IsZero() {
			end = r.Ended.UnixMilli()
		}
		if !r.Expires.IsZero() {
			expires = r.Expires.UnixMilli()
		}
		_, err = tx.Exec(`INSERT INTO calls(id,session,task,target,tool,grant_id,started,expires,ended,status)
 VALUES (?,?,?,?,?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET status=excluded.status, ended=excluded.ended`,
			r.ID, owner, r.Task, r.Target, r.Tool, r.GrantID, r.Started.UnixMilli(), expires, end, r.Status)
		if err != nil {
			return nil, err
		}
		if receipt := r.Receipt; receipt.Files > 0 {
			_, err = tx.Exec("INSERT OR REPLACE INTO exports VALUES (?,?,?,?,?)",
				r.ID, receipt.Rows, receipt.Files, receipt.Masked, receipt.Truncated)
			if err != nil {
				return nil, err
			}
		}
	}
	if beat || closing || len(changes) > 0 {
		if err := prune(tx, now); err != nil {
			return nil, err
		}
	}
	rows, err := tx.Query("SELECT id FROM calls WHERE session=? AND requested=1 AND ended IS NULL", owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var requests []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		requests = append(requests, id)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return requests, nil
}
