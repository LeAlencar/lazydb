package schedule

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/export"
)

func TestCalendarOccurrences(t *testing.T) {
	for _, tc := range []struct {
		def  Definition
		now  string
		want []string
	}{
		{Definition{Weekly: "sunday 02:30", Zone: "America/New_York"}, "2026-03-01T08:00:00Z",
			[]string{"2026-03-15T02:30:00-04:00", "2026-03-22T02:30:00-04:00", "2026-03-29T02:30:00-04:00"}},
		{Definition{Weekly: "Mon 00:00", Zone: "Asia/Tokyo"}, "2026-03-08T14:59:59Z",
			[]string{"2026-03-09T00:00:00+09:00", "2026-03-16T00:00:00+09:00", "2026-03-23T00:00:00+09:00"}},
		{Definition{Monthly: "31 08:30", Zone: "UTC"}, "2026-01-31T08:30:00Z",
			[]string{"2026-03-31T08:30:00Z", "2026-05-31T08:30:00Z", "2026-07-31T08:30:00Z"}},
		{Definition{Monthly: "29 09:00", Zone: "UTC"}, "2028-01-29T09:00:00Z",
			[]string{"2028-02-29T09:00:00Z", "2028-03-29T09:00:00Z", "2028-04-29T09:00:00Z"}},
		{Definition{Cron: "0 9 29 2 *", Zone: "UTC"}, "2096-02-29T09:00:00Z",
			[]string{"2104-02-29T09:00:00Z", "2108-02-29T09:00:00Z", "2112-02-29T09:00:00Z"}},
		{Definition{Cron: "*/15 8-12/2 * * 1-5", Zone: "UTC"}, "2026-03-06T12:30:00Z",
			[]string{"2026-03-06T12:45:00Z", "2026-03-09T08:00:00Z", "2026-03-09T08:15:00Z"}},
		{Definition{Cron: "*/5 * * * *", Zone: "UTC"}, "2026-12-31T23:54:00Z",
			[]string{"2026-12-31T23:55:00Z", "2027-01-01T00:00:00Z", "2027-01-01T00:05:00Z"}},
		{Definition{Cron: "0 9 2 3 0,7", Zone: "UTC"}, "2026-02-01T00:00:00Z",
			[]string{"2026-03-01T09:00:00Z", "2026-03-02T09:00:00Z", "2026-03-08T09:00:00Z"}},
		{Definition{Cron: "30 1-3 * * 7", Zone: "America/New_York"}, "2026-03-08T06:00:00Z",
			[]string{"2026-03-08T01:30:00-05:00", "2026-03-08T03:30:00-04:00", "2026-03-15T01:30:00-04:00"}},
		{Definition{Cron: "45,15,15 1-2 * * *", Zone: "America/New_York"}, "2026-11-01T05:15:00Z",
			[]string{"2026-11-01T01:45:00-04:00", "2026-11-01T02:15:00-05:00", "2026-11-01T02:45:00-05:00"}},
	} {
		c, err := tc.def.clock()
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, at := range c.next(instant(t, tc.now)) {
			got = append(got, at.Format(time.RFC3339))
			if !c.due(at).Equal(at) {
				t.Errorf("planned %v, runner chose %v", at, c.due(at))
			}
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%+v after %s: got %v, want %v", tc.def, tc.now, got, tc.want)
		}
	}
}

func TestCalendarRejectsInvalidPlans(t *testing.T) {
	f := setup(t)
	for _, tc := range []struct{ timing, hint string }{
		{"", "exactly one"}, {"daily='09:00'\nweekly=''", "exactly one"},
		{"monthly='1 10:00'\ncron='0 9 * * *'", "exactly one"}, {"cron=''", "exactly one"},
		{"Weekly='Sun 08:30'", "weekly"}, {"weekly='private_day 12:30'", "weekday"},
		{"weekly='Tue 9:00'", "HH:MM"}, {"monthly='00 08:30'", "1 to 31"},
		{"monthly='32 09:00'", "1 to 31"}, {"monthly='+1 12:30'", "1 to 31"},
		{"monthly='01 24:00'", "HH:MM"}, {"cron='0 8 * *'", "five"},
		{"cron='0 0 8 * * 1'", "five"}, {"cron='@private_value'", "five"},
		{"cron='0 9 * * MON'", "five"}, {"cron='60 9 * * *'", "minute"},
		{"cron='1,,2 9 * * *'", "minute"}, {"cron='5/10 9 * * *'", "minute"},
		{"cron='*/0 9 * * *'", "minute"}, {"cron='*/9999999999999999999999 9 * * *'", "minute"},
		{"cron='0 24 * * *'", "hour"}, {"cron='0 9-8 * * *'", "hour"},
		{"cron='0 9 0 * *'", "day"}, {"cron='0 9 * 13 *'", "month"},
		{"cron='0 9 * * 8'", "weekday"}, {"cron='0 9 31 2 *'", "20 years"},
		{"cron='* * * * *'", "5 minutes"}, {"cron='*/4 9 * * 1'", "5 minutes"},
		{"cron='0,3 9 * * *'", "5 minutes"}, {"cron='0,59 0,23 * * *'", "5 minutes"},
		{"cron='0-59/7 * * * *'", "5 minutes"},
	} {
		writeFile(t, f.job, strings.Replace(f.body, "daily='09:00'", tc.timing, 1))
		if _, err := Review("send", f.job, f.now, true); err == nil || !strings.Contains(err.Error(), tc.hint) || strings.Contains(err.Error(), "private_") {
			t.Errorf("%q: expected %q without input, got %v", tc.timing, tc.hint, err)
		}
	}
	if _, err := os.Stat(f.state); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("rejected plan changed state")
	}
}

func TestCalendarSavedTiming(t *testing.T) {
	for _, tc := range []struct{ timing, skipped, due string }{
		{"weekly='Mon 09:00'", "2026-02-01", "2026-02-02"},
		{"monthly='31 09:00'", "2026-02-28", "2026-03-31"},
	} {
		t.Run(tc.timing, func(t *testing.T) {
			f := setup(t)
			f.now = instant(t, "2026-01-31T12:00:00Z")
			writeFile(t, f.job, strings.Replace(f.body, "daily='09:00'", tc.timing, 1))
			f.enable(t)
			checkRun(t, instant(t, tc.skipped+"T23:59:59Z"), "not_due", false)
			r := checkRun(t, instant(t, tc.due+"T10:00:00Z"), "success", false)
			if !r.ScheduledAt.Equal(instant(t, tc.due+"T09:00:00Z")) || r.FirstMissedAt != nil {
				t.Fatal("invalid calendar window", r)
			}
			if _, err := os.Stat(filepath.Join(f.out, "send-"+tc.due+".csv")); err != nil {
				t.Fatal(err)
			}
			// Changing only the time still requires fresh approval.
			path := filepath.Join(f.state, "send.json")
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			writeFile(t, path, strings.Replace(string(raw), "09:00", "11:00", 1))
			if _, err := Review("send", "", f.now, false); !errors.Is(err, errChanged) {
				t.Fatal("calendar change was not pinned", err)
			}
			checkRun(t, instant(t, tc.due+"T11:00:00Z"), "invalid_plan", true)
		})
	}
}

func TestCronPollingWindows(t *testing.T) {
	f := setup(t)
	writeFile(t, f.job, strings.Replace(f.body, "daily='09:00'", "cron='*/15 8-9 * * 1-5'", 1))
	f.enable(t) // Friday at exactly 08:00.
	at := func(minutes int) time.Time { return f.now.Add(time.Duration(minutes) * time.Minute) }
	checkRun(t, at(14), "not_due", false)
	r := checkRun(t, at(34), "success", false)
	if !r.ScheduledAt.Equal(at(30)) || !r.StartedAt.Equal(at(34)) || r.FirstMissedAt == nil || !r.FirstMissedAt.Equal(at(15)) {
		t.Fatalf("incorrect missed window: %+v", r)
	}
	checkRun(t, at(35), "already_attempted", false)
	checkRun(t, at(15), "already_attempted", false)
	p, err := Review("send", "", at(15), false)
	if err != nil || !p.NextRuns[0].Equal(at(45)) {
		t.Fatal("replayed occurrence after clock rollback", p, err)
	}
	if r := checkRun(t, at(45), "success", false); r.FirstMissedAt != nil {
		t.Fatal("unexpected missed occurrence")
	}
	for _, suffix := range []string{"0830", "0845"} {
		b, err := os.ReadFile(filepath.Join(f.out, "send-2026-03-06-"+suffix+".csv"))
		if err != nil || bytes.Contains(b, []byte("private_")) || bytes.Count(b, []byte("[REDACTED]")) != 4 {
			t.Fatal("missing or unmasked cron output", err)
		}
	}
	t.Setenv("SCHEDULE_DEMO_ONLY", "")
	checkRun(t, at(60), "profile_failed", true)
	t.Setenv("SCHEDULE_DEMO_ONLY", db.DemoDSN)
	checkRun(t, at(61), "already_attempted", false)
	if _, err := Change("send", "pause", at(62)); err != nil {
		t.Fatal(err)
	}
	checkRun(t, at(75), "paused", false)
	if _, err := Change("send", "resume", at(90)); err != nil {
		t.Fatal(err)
	}
	checkRun(t, at(90), "not_due", false)
	if r := checkRun(t, at(105), "success", false); r.FirstMissedAt != nil {
		t.Fatal("paused period counted as missed")
	}
	checkRun(t, f.now.AddDate(0, 0, 1), "not_due", false)
	r = checkRun(t, f.now.AddDate(0, 0, 4), "success", false)
	if r.FirstMissedAt == nil || !r.FirstMissedAt.Equal(f.now.AddDate(0, 0, 3)) {
		t.Fatal("missing Monday window", r)
	}
	list, err := List()
	if err != nil || len(list) != 1 || list[0].LastSuccess == nil || !list[0].LastSuccess.Equal(*r.ScheduledAt) ||
		list[0].LastFailure == nil || list[0].LastFailure.Status != "profile_failed" || !list[0].LastFailure.ScheduledAt.Equal(at(60)) {
		t.Fatal("wrong last outcomes", list, err)
	}
}

func TestCronInterruptedClaimAcrossFold(t *testing.T) {
	f := setup(t)
	f.now = instant(t, "2026-11-01T05:00:00Z")
	writeFile(t, f.job, strings.NewReplacer("daily='09:00'", "cron='15,45 1,2 * * *'", "UTC", "America/New_York").Replace(f.body))
	f.enable(t)
	first := f.now.Add(15 * time.Minute)
	second := f.now.Add(45 * time.Minute)
	func() {
		defer func() {
			if recover() != "simulate exit" {
				t.Fatal("expected interruption after claim")
			}
		}()
		_, _ = run(t.Context(), "send", first, func(_ *state, _ context.Context, _, _ time.Time) (export.Summary, string) {
			if _, err := Run(t.Context(), "send", second); !errors.Is(err, errBusy) {
				t.Fatal("overlap accepted", err)
			}
			panic("simulate exit")
		})
	}()
	checkRun(t, first, "already_attempted", false)
	// 01:05 EST follows both 01:15 and 01:45 EDT.
	r := checkRun(t, instant(t, "2026-11-01T06:05:00Z"), "success", false)
	if !r.ScheduledAt.Equal(second) || r.FirstMissedAt != nil {
		t.Fatal("wrong occurrence during fold", r)
	}
	checkRun(t, second.Add(time.Hour), "already_attempted", false)
	items, err := Receipts("send")
	if err != nil || len(items) != 2 || items[1].Status != "claimed" || !items[1].ScheduledAt.Equal(first) {
		t.Fatal(items, err)
	}
	list, err := List()
	if err != nil || len(list) != 1 || list[0].LastFailure != nil {
		t.Fatal("unknown outcome reported as failure", list, err)
	}
}

func TestLegacyDailyState(t *testing.T) {
	f := setup(t)
	f.enable(t)
	path := filepath.Join(f.state, "send.json")
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var saved state
	if err := json.Unmarshal(original, &saved); err != nil {
		t.Fatal(err)
	}
	// Preserve the original canonical field order for the pinned digest
	// and for old files without calendar keys or outcome summaries.
	legacy := fmt.Sprintf(`{"name":"send","definition":{"profile":"reader","preset":"review","directory":%q,"daily":"09:00","zone":"UTC","timeout":"45s","limit":2},"fingerprint":%q,"enabled_at":"2026-03-06T08:00:00Z","paused":false,"receipts":[]}`, f.out, saved.Fingerprint)
	if string(original) != legacy {
		t.Fatal("daily state format changed")
	}
	legacy = strings.Replace(legacy, "[]", `[{"name":"send","status":"profile_failed","scheduled_at":"2026-03-06T09:00:00Z","started_at":"2026-03-06T09:01:00Z"}]`, 1)
	writeFile(t, path, legacy)
	list, err := List()
	if err != nil || len(list) != 1 || list[0].LastFailure == nil || list[0].LastFailure.Status != "profile_failed" {
		t.Fatal(list, err)
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != legacy {
		t.Fatal("listing rewrote legacy state")
	}
	checkRun(t, f.now.Add(time.Hour), "already_attempted", false)
	checkRun(t, f.now.Add(25*time.Hour), "success", false)
}
