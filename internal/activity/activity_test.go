package activity

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/errcode"
)

func isolated(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, key := range []string{"HOME", "XDG_CONFIG_HOME", "APPDATA", "USERPROFILE"} {
		t.Setenv(key, dir)
	}
	cfg, err := config.Path()
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(filepath.Dir(cfg), "activity")
}

func TestOptInAndPermissions(t *testing.T) {
	dir := isolated(t)
	t.Setenv(Environment, "")
	ctx, closeSession, err := Start(t.Context(), "private", false, false)
	closeSession()
	if err != nil || ctx != t.Context() {
		t.Fatal("disabled session instrumented")
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("ordinary startup wrote a store")
	}
	t.Setenv(Environment, "1")
	_, closeSession, err = Start(t.Context(), "private", false, false)
	if err != nil {
		t.Fatal(err)
	}
	closeSession()
	if runtime.GOOS == "windows" {
		return
	}
	path := filepath.Join(dir, "requests.db")
	for name, want := range map[string]os.FileMode{dir: 0700, path: 0600} {
		info, err := os.Stat(name)
		if err != nil || info.Mode().Perm() != want {
			t.Fatal("insecure activity permissions")
		}
		if err := os.Chmod(name, want|0044); err != nil {
			t.Fatal(err)
		}
		if _, err := Read(); err != errStore {
			t.Fatal("shared storage accepted")
		}
		if err := os.Chmod(name, want); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Link(path, path+".link"); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(); err != errStore {
		t.Fatal("hardlink accepted")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path+".link", path); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(); err != errStore {
		t.Fatal("symlink accepted")
	}
}

// Drive the publisher synchronously so that a cancellation can race with a
// completion and a second operator without depending on wall clock timing.
func TestConcurrentRequestAndReview(t *testing.T) {
	isolated(t)
	s := &session{id: "TESTSESSION", target: "demo", calls: map[string]*call{}}
	parent := context.WithValue(t.Context(), sessionKey{}, s)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ctx = Begin(parent, ctx, cancel, "query", Scope{})
	other := Begin(parent, t.Context(), nil, "private_tool", Scope{Profile: "private_name"})
	flush := func() Snapshot {
		t.Helper()
		if err := s.flush(false); err != nil {
			t.Fatal(err)
		}
		view, err := Read()
		if err != nil {
			t.Fatal(err)
		}
		return view
	}
	PendingReview(ctx, true)
	view := flush()
	if len(view.Review) != 1 || len(view.Running) != 1 || view.Running[0].Tool != "unknown" || view.Running[0].Target != Profile("private_name") {
		t.Fatal(view)
	}
	id := view.Review[0].ID
	PendingReview(ctx, false)
	if view = flush(); len(view.Running) != 2 || len(view.Review) != 0 {
		t.Fatal(view)
	}
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for range 2 {
		wg.Go(func() { results <- RequestCancel(id) })
	}
	wg.Wait()
	if (<-results == nil) == (<-results == nil) {
		t.Fatal("expected a single conditional update")
	}
	view = flush()
	if ctx.Err() != context.Canceled || other.Err() != nil || len(view.Recent) != 0 {
		t.Fatal("wrong cancellation or premature outcome")
	}
	for _, r := range view.Running {
		if (r.Status == Requested) != (r.ID == id) {
			t.Fatal(view)
		}
	}
	Finish(ctx, errcode.Cancelled)
	Finish(other, "")
	view = flush()
	if len(view.Running) != 0 || len(view.Recent) != 2 || RequestCancel(id) == nil {
		t.Fatal(view)
	}
	for _, r := range view.Recent {
		if (r.Status == "cancelled") != (r.ID == id) {
			t.Fatal(view)
		}
	}
}

func TestRetentionAndStaleSession(t *testing.T) {
	isolated(t)
	s := &session{id: "TESTSESSION", target: "demo", calls: map[string]*call{}}
	parent := context.WithValue(t.Context(), sessionKey{}, s)
	for range recentLimit + 5 {
		ctx := Begin(parent, t.Context(), nil, "run_report", Scope{})
		StageReceipt(ctx, Receipt{Files: 1})
		Finish(ctx, "")
	}
	_ = Begin(parent, t.Context(), nil, "query", Scope{})
	if err := s.flush(false); err != nil {
		t.Fatal(err)
	}
	view, err := Read()
	if err != nil || len(view.Running) != 1 || len(view.Recent) != recentLimit {
		t.Fatal("retention limit lost live work or exceeded history cap", err)
	}
	db, err := open()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	count := func(want int) {
		t.Helper()
		var n int
		if err := db.QueryRow("SELECT count(*) FROM exports").Scan(&n); err != nil || n != want {
			t.Fatalf("retained %d exports, want %d: %v", n, want, err)
		}
	}
	count(recentLimit)
	if _, err = db.Exec("UPDATE sessions SET seen=0; UPDATE calls SET ended=1 WHERE ended IS NOT NULL"); err != nil {
		t.Fatal(err)
	}
	if RequestCancel(view.Running[0].ID) == nil {
		t.Fatal("accepted stale cancellation")
	}
	view, err = Read()
	if err != nil || view.Sessions != 0 || len(view.Recent)+len(view.Running) != 0 {
		t.Fatal("stale cleanup failed", err)
	}
	count(0)
	// A paused process can resume after another writer reaps its lease.
	s.lastBeat = s.lastBeat.Add(-stale)
	if err := s.flush(false); err != nil {
		t.Fatal(err)
	}
	if view, err = Read(); err != nil || len(view.Running) != 1 || view.Sessions != 1 {
		t.Fatal("resumed publisher did not restore its live request", err)
	}
}

func TestReceiptRequiresFinalSuccess(t *testing.T) {
	for _, tool := range []string{"run_report", "propose_export"} {
		t.Run(tool, func(t *testing.T) {
			checkFinalReceipt(t, tool)
		})
	}
}

func checkFinalReceipt(t *testing.T, tool string) {
	isolated(t)
	s := &session{id: "TESTSESSION", target: "demo", calls: map[string]*call{}}
	parent := context.WithValue(t.Context(), sessionKey{}, s)
	receipt := Receipt{Files: 2, Masked: 1} // A successful empty export.
	for _, code := range []errcode.Code{"", errcode.Cancelled, errcode.Timeout, errcode.PermissionDenied, errcode.InvalidInput} {
		ctx := Begin(parent, t.Context(), nil, tool, Scope{})
		StageReceipt(ctx, receipt)
		if err := s.flush(false); err != nil {
			t.Fatal(err)
		}
		view, err := Read()
		if err != nil || len(view.Running) != 1 || view.Running[0].Receipt.Files != 0 {
			t.Fatal("published unvalidated receipt", err)
		}
		Finish(ctx, code)
	}
	if err := s.flush(true); err != nil {
		t.Fatal(err)
	}
	view, err := Read()
	if err != nil || len(view.Recent) != 5 {
		t.Fatal(view, err)
	}
	for _, r := range view.Recent {
		if r.Status == "ok" && r.Receipt != receipt || r.Status != "ok" && r.Receipt != (Receipt{}) {
			t.Fatal("incorrect final receipt", r)
		}
	}
}
