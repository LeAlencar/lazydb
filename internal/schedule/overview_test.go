package schedule

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestReportCenterScheduleOverview(t *testing.T) {
	f := setup(t)
	f.enable(t)
	checkRun(t, f.now.Add(time.Hour), "success", false)
	if err := os.Remove(filepath.Join(f.reports, "review.preset.toml")); err != nil {
		t.Fatal(err)
	}
	if _, err := Change("send", "pause", f.now); err != nil {
		t.Fatal(err)
	}
	if other, err := ForProfile(t.Context(), "Reader"); err != nil || len(other) != 0 {
		t.Fatal("incorrect profile match", other, err)
	}
	jobs, err := ForProfile(t.Context(), "reader")
	if err != nil || len(jobs) != 1 || jobs[0].Preset != "review" || jobs[0].Status != "paused" ||
		jobs[0].Latest == nil || jobs[0].Latest.Status != "success" || *jobs[0].Latest.RowCount != 2 {
		t.Fatal("lost outcome with an unavailable preset", jobs, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := ForProfile(ctx, "reader"); !errors.Is(err, context.Canceled) {
		t.Fatal("canceled read", err)
	}
}
