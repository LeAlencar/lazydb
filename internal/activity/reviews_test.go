package activity

import (
	"crypto/rand"
	"os"
	"testing"
	"time"
)

func TestAgentInboxPublishedReviews(t *testing.T) {
	dir := isolated(t)
	read := func(want int, overflow bool) []PendingCall {
		t.Helper()
		got, more, err := ReadPending(t.Context())
		if err != nil || len(got) != want || more != overflow {
			t.Fatalf("got %d reviews, more=%t, err=%v", len(got), more, err)
		}
		return got
	}
	read(0, false)
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("opening the inbox initialized a store")
	}
	now := time.Now()
	row := func(tool string) Record {
		return Record{ID: rand.Text(), Tool: tool, Status: Review, Started: now, Task: "private task", Target: "private target"}
	}
	live, expired, ended, cancelled := row("query"), row("run_report"), row("query"), row("query")
	expired.Expires = now.Add(-time.Second)
	ended.Ended = now
	if _, err := syncRecords("owner", []Record{live, expired, ended, cancelled, row("private tool")}, true, false); err != nil {
		t.Fatal(err)
	}
	if err := RequestCancel(cancelled.ID); err != nil {
		t.Fatal(err)
	}
	if got := read(1, false)[0]; got.ID != live.ID || got.Tool != "query" {
		t.Fatal("lost published identity")
	}
	var many []Record
	for range recentLimit {
		r := row("propose_export")
		r.Started = now.Add(time.Second)
		many = append(many, r)
	}
	if _, err := syncRecords("owner", many, true, false); err != nil {
		t.Fatal(err)
	}
	if read(recentLimit, true)[0].ID != live.ID {
		t.Fatal("expected oldest first")
	}
	if _, err := syncRecords("owner", nil, false, true); err != nil {
		t.Fatal(err)
	}
	read(0, false)
}
