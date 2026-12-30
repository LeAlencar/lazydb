package activity

import (
	"context"
	"regexp"
	"time"
)

// PendingCall carries the full publisher ID for cancellation. It is never
// sufficient for an approval, which belongs to a live private socket.
type PendingCall struct {
	ID, Tool string
	Expires  time.Time
}

var publisherID = regexp.MustCompile(`^[A-Z2-7]{26,64}$`)

// ReadPending reads a bounded, read-only snapshot across publishers for
// the operator inbox. Do not load task labels, targets or completed calls.
func ReadPending(ctx context.Context) ([]PendingCall, bool, error) {
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	db, err := existingStore()
	if err != nil || db == nil {
		return nil, false, err
	}
	defer db.Close()
	now := time.Now()
	rows, err := db.QueryContext(ctx, `
 SELECT id, tool, expires FROM calls WHERE ended IS NULL AND status = ? AND requested = 0
 AND session IN (SELECT id FROM sessions WHERE seen >= ?)
 AND (expires = 0 OR expires > ?) AND tool IN ('query','run_report','propose_export')
 ORDER BY started, id LIMIT ?`, Review, now.Add(-stale).UnixMilli(), now.UnixMilli(), recentLimit+1)
	if err != nil {
		return nil, false, errStore
	}
	defer rows.Close()
	var calls []PendingCall
	for rows.Next() {
		var c PendingCall
		var expires int64
		if rows.Scan(&c.ID, &c.Tool, &expires) != nil || !publisherID.MatchString(c.ID) {
			return nil, false, errStore
		}
		if expires != 0 {
			c.Expires = time.UnixMilli(expires)
		}
		calls = append(calls, c)
	}
	if rows.Err() != nil {
		return nil, false, errStore
	}
	return calls[:min(recentLimit, len(calls))], len(calls) > recentLimit, nil
}
