package activity

import (
	"context"
	"database/sql"
	"path/filepath"
	"regexp"
	"time"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/privatedb"
)

// Overview contains only the public references needed to find a call in
// Activity. In particular, never read task labels or arbitrary tool names.
type Overview struct {
	Reviews, Reports []Notice
	MoreReviews      bool
}

type Notice struct {
	ShortID, Status string
	Time            time.Time
}

var publicCallID = regexp.MustCompile(`^[A-Z2-7]{8}$`)

func existingStore() (*sql.DB, error) {
	cfg, err := config.Path()
	if err != nil {
		return nil, errStore
	}
	return privatedb.ReadExisting(filepath.Join(filepath.Dir(cfg), "activity", "requests.db"), private)
}

// ReadOverview is a single, bounded snapshot. Unlike the Activity monitor,
// it must never initialize or prune the publisher's store. A nonempty target
// restricts both lists to a saved profile fingerprint or the demo.
func ReadOverview(ctx context.Context, target string) (Overview, error) {
	if err := ctx.Err(); err != nil {
		return Overview{}, err
	}
	db, err := existingStore()
	if err != nil || db == nil {
		return Overview{}, err
	}
	defer db.Close()

	// Apply the publisher's retention before narrowing by tool and target.
	now := time.Now()
	rows, err := db.QueryContext(ctx, `
 WITH pending AS (
   SELECT id, started, status FROM calls WHERE ended IS NULL AND status = ? AND requested = 0
    AND session IN (SELECT id FROM sessions WHERE seen >= ?)
    AND (expires = 0 OR expires > ?) AND (? = '' OR target = ?)
   ORDER BY started, id LIMIT ?
 ), recent AS (
   SELECT id, target, tool, status, ended, rowid AS seq FROM calls WHERE ended >= ?
   ORDER BY ended DESC, rowid DESC LIMIT ?
 ), selected AS (
   SELECT id, started AS stamp, status, 0 AS completed, 0 AS seq FROM pending
   UNION ALL
   SELECT id, ended, CASE WHEN status = 'ok' AND truncated = 1
     THEN 'truncated' ELSE status END, 1, seq
   FROM recent LEFT JOIN exports ON call_id=id
   WHERE tool IN ('run_report','propose_export') AND (? = '' OR target = ?)
 )
 SELECT substr(id,1,8), stamp, substr(status,1,16), completed FROM selected
 ORDER BY completed, CASE WHEN completed THEN -stamp ELSE stamp END, seq DESC, id`,
		Review, now.Add(-stale).UnixMilli(), now.UnixMilli(), target, target, recentLimit+1,
		now.Add(-retention).UnixMilli(), recentLimit, target, target)
	if err != nil {
		return Overview{}, errStore
	}
	defer rows.Close()
	var out Overview
	for rows.Next() {
		var n Notice
		var ms int64
		var completed bool
		if rows.Scan(&n.ShortID, &ms, &n.Status, &completed) != nil || !publicCallID.MatchString(n.ShortID) {
			return Overview{}, errStore
		}
		n.Time = time.UnixMilli(ms)
		if !completed {
			if len(out.Reviews) < recentLimit {
				out.Reviews = append(out.Reviews, n)
			} else {
				out.MoreReviews = true
			}
			continue
		}
		switch n.Status {
		case "ok", "truncated", "denied", "cancelled", "timeout", "error":
			out.Reports = append(out.Reports, n)
		default:
			return Overview{}, errStore
		}
	}
	if rows.Err() != nil {
		return Overview{}, errStore
	}
	return out, nil
}
