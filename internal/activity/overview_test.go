package activity

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestHomeOverviewPrivateActivity(t *testing.T) {
	dir := isolated(t)
	if result, err := ReadOverview(t.Context(), ""); err != nil || len(result.Reviews)+len(result.Reports) != 0 {
		t.Fatal("missing store", err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("overview initialized activity")
	}
	now := time.Now()
	target := Profile("North")
	call := func(status, tool string) Record {
		r := Record{ID: rand.Text(), Target: target, Started: now, Task: "private task", Status: status, Tool: tool}
		if status != Review {
			r.Ended = now
		}
		return r
	}
	pending := call(Review, "query")
	expired := call(Review, "query")
	expired.Expires = now.Add(-time.Second)
	other := call(Review, "run_report")
	other.Target = Profile("north")
	cancelled := call(Review, "query")
	export := call("ok", "run_report")
	export.Receipt = Receipt{Files: 1, Truncated: true}
	denied := call("denied", "propose_export")
	if _, err := syncRecords("owner", []Record{pending, expired, other, cancelled, export, denied, call("ok", "query")}, true, false); err != nil {
		t.Fatal(err)
	}
	if err := RequestCancel(cancelled.ID); err != nil {
		t.Fatal(err)
	}
	result, err := ReadOverview(t.Context(), target)
	if err != nil || len(result.Reviews) != 1 || result.Reviews[0].ShortID != pending.ID[:8] || len(result.Reports) != 2 ||
		result.Reports[0].Status != "denied" || result.Reports[1].Status != "truncated" {
		t.Fatal("wrong live reviews or report outcomes", result, err)
	}
	db, err := open()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("UPDATE sessions SET seen=0; UPDATE calls SET ended=0 WHERE ended IS NOT NULL"); err != nil {
		t.Fatal(err)
	}
	result, err = ReadOverview(t.Context(), "")
	if err != nil || len(result.Reviews)+len(result.Reports) != 0 {
		t.Fatal("stale data", result, err)
	}
	var count int
	if err := db.QueryRow("SELECT count(*) FROM calls").Scan(&count); err != nil || count != 7 {
		t.Fatal("Home pruned publisher data", count, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := ReadOverview(ctx, ""); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestHomeOverviewActivityBoundAndUnsafeSidecar(t *testing.T) {
	dir := isolated(t)
	var calls []Record
	for i := range recentLimit + 3 {
		calls = append(calls, Record{ID: rand.Text(), Target: "demo", Started: time.Unix(int64(i), 0), Status: Review})
	}
	if _, err := syncRecords("owner", calls, true, false); err != nil {
		t.Fatal(err)
	}
	view, err := ReadOverview(t.Context(), "demo")
	if err != nil || !view.MoreReviews || len(view.Reviews) != recentLimit || view.Reviews[0].ShortID != calls[0].ID[:8] {
		t.Fatal("reviews must be bounded and oldest first", len(view.Reviews), err)
	}
	if err := os.Mkdir(filepath.Join(dir, "requests.db-wal"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadOverview(t.Context(), "demo"); err == nil {
		t.Fatal("unsafe activity accepted")
	}
}
