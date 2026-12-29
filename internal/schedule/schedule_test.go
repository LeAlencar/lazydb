package schedule

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/export"
)

func instant(t *testing.T, s string) time.Time {
	t.Helper()
	v, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestDailyCivilTime(t *testing.T) {
	for _, tc := range []struct{ zone, daily, now, first, second string }{
		{"America/New_York", "02:30", "2026-03-07T05:00:00Z", "2026-03-07T02:30:00-05:00", "2026-03-09T02:30:00-04:00"},
		{"America/New_York", "01:30", "2026-11-01T05:00:00Z", "2026-11-01T01:30:00-04:00", "2026-11-02T01:30:00-05:00"},
		{"America/New_York", "01:30", "2026-11-01T06:00:00Z", "2026-11-02T01:30:00-05:00", "2026-11-03T01:30:00-05:00"},
		{"Australia/Lord_Howe", "01:45", "2026-04-04T13:00:00Z", "2026-04-05T01:45:00+11:00", "2026-04-06T01:45:00+10:30"},
		{"Pacific/Apia", "09:00", "2011-12-29T16:00:00Z", "2011-12-29T09:00:00-10:00", "2011-12-31T09:00:00+14:00"},
	} {
		d, err := (Definition{Zone: tc.zone, Daily: tc.daily}).clock()
		if err != nil {
			t.Fatal(err)
		}
		runs := d.next(instant(t, tc.now))
		if len(runs) != 3 || runs[0].Format(time.RFC3339) != tc.first || runs[1].Format(time.RFC3339) != tc.second || !runs[2].After(runs[1]) {
			t.Errorf("%s %s: %v", tc.zone, tc.now, runs)
		}
	}
}

const preset = `report = "orders"
mask = ["label"]
formats = ["csv","html"]
theme = "team.json"
defaults = { note = "private_default", first = 101 }
`
const sampleSQL = "SELECT id, {{note:text}} AS label, 'private_row' AS email FROM orders WHERE id >= {{first:int}} ORDER BY id"
const profile = `{"connections":[{"name":"reader","env":"SCHEDULE_DEMO_ONLY","required_report_masks":{"Orders":["email"]}}]}`

type fixture struct {
	config, reports, state, out, job, body string
	now                                    time.Time
}

func writeFile(t *testing.T, path, data string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
}

func setup(t *testing.T) fixture {
	t.Helper()
	dir := t.TempDir()
	for _, key := range []string{"HOME", "XDG_CONFIG_HOME", "USERPROFILE", "APPDATA"} {
		t.Setenv(key, dir)
	}
	t.Setenv("SCHEDULE_DEMO_ONLY", db.DemoDSN)
	t.Setenv("LAZYDB_DSN", "invalid-private-dsn")
	path, err := config.Path()
	if err != nil {
		t.Fatal(err)
	}
	f := fixture{config: path, reports: filepath.Join(filepath.Dir(path), "reports"), state: filepath.Join(filepath.Dir(path), "schedules"), out: t.TempDir(), job: filepath.Join(dir, "job.toml"), now: instant(t, "2026-03-06T08:00:00Z")}
	if err := os.MkdirAll(f.reports, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(f.out, 0700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, f.config, profile)
	writeFile(t, filepath.Join(f.reports, "orders.sql"), sampleSQL)
	writeFile(t, filepath.Join(f.reports, "review.preset.toml"), preset)
	writeFile(t, filepath.Join(f.reports, "team.json"), `{"version":1,"title":"Team bulletin"}`)
	f.body = fmt.Sprintf("profile='reader'\npreset='review'\ndaily='09:00'\nzone='UTC'\ndirectory=%q\nlimit=2\ntimeout='45s'\n", f.out)
	writeFile(t, f.job, f.body)
	return f
}

func (f fixture) enable(t *testing.T) {
	t.Helper()
	if _, err := Review("send", f.job, f.now, true); err != nil {
		t.Fatal(err)
	}
}

func checkRun(t *testing.T, now time.Time, status string, fail bool) Receipt {
	t.Helper()
	r, err := Run(t.Context(), "send", now)
	if r.Status != status || (err != nil) != fail {
		t.Fatalf("want %s, got %+v, %v", status, r, err)
	}
	return r
}

func TestScheduledClientTheme(t *testing.T) {
	f := setup(t)
	writeFile(t, filepath.Join(f.reports, "review.preset.toml"), strings.ReplaceAll(preset, "theme = \"team.json\"", ""))
	writeFile(t, f.config, strings.TrimSuffix(profile, "}")+`,"clients":[{"name":"team","profiles":["reader"],"report_theme":"team.json"}]}`)
	plan, err := Review("send", f.job, f.now, false)
	if err != nil || !plan.HasTheme {
		t.Fatal(plan, err)
	}
	f.enable(t)
	checkRun(t, f.now.Add(time.Hour), "success", false)
	b, err := os.ReadFile(filepath.Join(f.out, "send-2026-03-06.html"))
	if err != nil || !bytes.Contains(b, []byte("Team bulletin")) {
		t.Fatal("client theme missing", err)
	}
	writeFile(t, f.config, profile)
	if _, err := Review("send", "", f.now, false); !errors.Is(err, errChanged) {
		t.Fatal("theme choice was not pinned", err)
	}
}

func TestLocalLifecycle(t *testing.T) {
	f := setup(t)
	plan, err := Review("send", f.job, f.now, false)
	if err != nil || plan.Status != "planned" || plan.Profile != "reader" || plan.Report != "orders" || plan.Preset != "review" || plan.ProfileMasks != 1 || plan.PresetMasks != 1 || !plan.HasTheme || plan.Parameters != 2 || !plan.NextRuns[0].Equal(f.now.Add(time.Hour)) {
		t.Fatalf("bad plan: %+v %v", plan, err)
	}
	if _, err := os.Stat(f.state); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("planning wrote state")
	}
	f.enable(t)
	if _, err := Review("send", f.job, f.now, true); err == nil {
		t.Fatal("overwrote enabled schedule")
	}
	writeFile(t, f.job, "later edits do not change the saved definition")
	saved, err := Review("send", "", f.now, false)
	if err != nil || saved.Status != "enabled" || saved.Report != plan.Report || !slices.Equal(saved.NextRuns, plan.NextRuns) {
		t.Fatal("could not inspect the enabled plan", err)
	}
	checkRun(t, f.now, "not_due", false)
	if _, err := Change("send", "pause", f.now); err != nil {
		t.Fatal(err)
	}
	checkRun(t, f.now.Add(time.Hour), "paused", false)
	if _, err := Change("send", "resume", f.now.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	checkRun(t, f.now.Add(3*time.Hour), "not_due", false)
	// Skip two entire dates and poll late. Just today's slot may run.
	today := f.now.Add(3*24*time.Hour + 4*time.Hour)
	r := checkRun(t, today, "success", false)
	if *r.RowCount != 2 || r.Metadata.Completeness != "incomplete" || !slices.Equal(r.Metadata.MaskedColumns, []int{1, 2}) {
		t.Fatalf("bad receipt %+v", r)
	}
	checkRun(t, today, "already_attempted", false)
	checkRun(t, today.Add(-24*time.Hour), "already_attempted", false)
	entries, err := os.ReadDir(f.out)
	if err != nil || len(entries) != 2 {
		t.Fatal("unexpected output set", entries, err)
	}
	for _, ext := range []string{"csv", "html"} {
		path := filepath.Join(f.out, "send-2026-03-09."+ext)
		b, err := os.ReadFile(path)
		if err != nil || bytes.Contains(b, []byte("private_")) || bytes.Count(b, []byte("[REDACTED]")) != 4 || ext == "html" && !bytes.Contains(b, []byte("Team bulletin")) {
			t.Fatal("incorrect preset export", ext, err)
		}
	}
	// Preexisting second file must survive. The first reservation rolls back.
	conflict := filepath.Join(f.out, "send-2026-03-10.html")
	writeFile(t, conflict, "previous file")
	tomorrow := today.Add(24 * time.Hour)
	checkRun(t, tomorrow, "conflict", true)
	if b, err := os.ReadFile(conflict); err != nil || string(b) != "previous file" {
		t.Fatal("overwrote existing file")
	}
	if _, err := os.Stat(filepath.Join(f.out, "send-2026-03-10.csv")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("partial output")
	}
	if err := os.Remove(conflict); err != nil {
		t.Fatal(err)
	}
	checkRun(t, tomorrow, "already_attempted", false)
	receipts, err := Receipts("send")
	if err != nil || len(receipts) != 2 || receipts[0].Status != "conflict" || receipts[1].Status != "success" {
		t.Fatal(receipts, err)
	}
	for _, path := range []string{f.state, filepath.Join(f.state, "send.lock"), filepath.Join(f.state, "send.json"), filepath.Join(f.out, "send-2026-03-09.csv")} {
		info, err := os.Lstat(path)
		if err != nil || !private(info) {
			t.Fatal("expected private storage", err)
		}
	}
	stateBytes, err := os.ReadFile(filepath.Join(f.state, "send.json"))
	if err != nil {
		t.Fatal(err)
	}
	receiptBytes, _ := json.Marshal(receipts)
	for _, v := range []string{"SCHEDULE_DEMO_ONLY", db.DemoDSN, "private_", "email", "label", "SELECT", "Team bulletin"} {
		if bytes.Contains(stateBytes, []byte(v)) {
			t.Fatal("state leaked source material")
		}
	}
	if bytes.Contains(receiptBytes, []byte(f.out)) {
		t.Fatal("receipt contains a local path")
	}
	if _, err := Change("send", "remove", tomorrow); err != nil {
		t.Fatal(err)
	}
	if list, err := List(); err != nil || len(list) != 0 {
		t.Fatal(list, err)
	}
	if entries, err := os.ReadDir(f.out); err != nil || len(entries) != 2 {
		t.Fatal("remove changed exports")
	}
	if _, err := Run(t.Context(), "send", tomorrow); !errors.Is(err, errMissing) {
		t.Fatal("removed job could run")
	}
}

func TestRunLockAndTimeout(t *testing.T) {
	f := setup(t)
	f.enable(t)
	now := f.now.Add(time.Hour)
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		r, err := run(t.Context(), "send", now, func(_ *state, ctx context.Context, _, _ time.Time) (export.Summary, string) {
			if _, err := Run(t.Context(), "send", now.Add(24*time.Hour)); !errors.Is(err, errBusy) {
				t.Fatal("overlapping run", err)
			}
			if _, err := Change("send", "remove", now); !errors.Is(err, errBusy) {
				t.Fatal("removed running job", err)
			}
			if items, err := Receipts("send"); err != nil || len(items) != 1 || items[0].Status != "claimed" {
				t.Fatal("missing durable claim", items, err)
			}
			<-ctx.Done()
			return export.Summary{}, "connection_failed"
		})
		if !errors.Is(err, context.DeadlineExceeded) || r.Status != "timeout" || time.Since(start) != 45*time.Second {
			t.Fatal("missing deadline", r, err)
		}
	})
	checkRun(t, now, "already_attempted", false)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Run(ctx, "send", now.Add(24*time.Hour)); !errors.Is(err, context.Canceled) {
		t.Fatal("ignored cancellation")
	}
	items, err := Receipts("send")
	if err != nil || len(items) != 1 || items[0].Status != "timeout" {
		t.Fatal(items, err)
	}
}

func TestRunnerFailsClosed(t *testing.T) {
	for _, tc := range []struct{ kind, status string }{
		{"masks", "export_failed"}, {"write", "export_failed"}, {"profile", "profile_failed"}, {"drift", "invalid_plan"}, {"production", "invalid_plan"}, {"secret", "connection_failed"}, {"moved", "destination_failed"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			f := setup(t)
			switch tc.kind {
			case "masks":
				writeFile(t, filepath.Join(f.reports, "orders.sql"), strings.Replace(sampleSQL, "AS email", "AS unmasked", 1))
			case "write":
				writeFile(t, filepath.Join(f.reports, "orders.sql"), "DELETE FROM orders WHERE id={{first:int}} OR status={{note:text}}")
			}
			f.enable(t)
			switch tc.kind {
			case "profile":
				t.Setenv("SCHEDULE_DEMO_ONLY", "")
			case "secret":
				t.Setenv("SCHEDULE_DEMO_ONLY", "mysql://u:private_credential@wrong:bad-port/db")
			case "drift":
				writeFile(t, filepath.Join(f.reports, "orders.sql"), sampleSQL+" LIMIT 1")
			case "production":
				writeFile(t, f.config, strings.Replace(profile, `"env"`, `"production":true,"env"`, 1))
			case "moved":
				if err := os.Remove(f.out); err != nil {
					t.Fatal(err)
				}
			}
			now := f.now.Add(time.Hour)
			r, err := Run(t.Context(), "send", now)
			if err == nil || strings.Contains(err.Error(), "private_") || r.Status != tc.status {
				t.Fatalf("wrong outcome: %v %v", r, err)
			}
			checkRun(t, now, "already_attempted", false)
			if entries, _ := os.ReadDir(f.out); len(entries) != 0 {
				t.Fatal("published output on failure")
			}
			items, err := Receipts("send")
			if err != nil || len(items) != 1 || items[0].Status != tc.status || items[0].Metadata != nil {
				t.Fatal(items, err)
			}
		})
	}
}

func TestRejectUnreviewablePlans(t *testing.T) {
	f := setup(t)
	for _, replace := range [][2]string{
		{"09:00", "9:00"}, {"09:00", "24:30"}, {"UTC", "Local"}, {"UTC", "Missing/Zone"}, {"45s", "0s"}, {"45s", "2h"}, {"limit=2", "limit=0"},
		{"reader", "mysql://private_url"}, {"reader", "unknown"}, {"preset='review'", "report='orders'\nformats=['csv']"}, {"preset='review'", "preset='review'\nformats=['csv']"},
		{"profile=", "Profile="}, {"profile=", "profile='private_duplicate'\nprofile="}, {"limit=2", "dsn='private_url'"}, {"limit=2", "params=['private_value']"},
		{"limit=2", "sql='private_sql'"}, {"limit=2", "command='private_command'"}, {fmt.Sprintf("%q", f.out), "'relative'"},
	} {
		writeFile(t, f.job, strings.Replace(f.body, replace[0], replace[1], 1))
		if _, err := Review("send", f.job, f.now, true); err == nil || strings.Contains(err.Error(), "private_") {
			t.Errorf("accepted or leaked invalid field %s: %v", replace[0], err)
		}
	}
	writeFile(t, f.job, f.body)
	for _, c := range []string{
		`{"name":"reader","env":"VARIABLE","production":true}`,
		`{"name":"reader","keyring":"dsn-0123456789abcdef0123456789abcdef"}`,
		`{"name":"reader","driver":"sqlite","database":"relative.db"}`,
		`{"name":"reader","env":"ONE"},{"name":"reader","env":"TWO"}`,
	} {
		writeFile(t, f.config, `{"connections":[`+c+`]}`)
		if _, err := Review("send", f.job, f.now, true); !errors.Is(err, errProfile) {
			t.Fatal("accepted unsupported target", err)
		}
	}
	if _, err := os.Stat(f.state); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("invalid plan created state")
	}
}

func TestPrivateState(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix modes")
	}
	f := setup(t)
	for _, path := range []string{f.job, f.out} {
		if err := os.Chmod(path, 0755); err != nil {
			t.Fatal(err)
		}
		if _, err := Review("send", f.job, f.now, true); err == nil {
			t.Fatal("accepted shared input or destination")
		}
		if err := os.Chmod(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	f.enable(t)
	path := filepath.Join(f.state, "send.json")
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(t.Context(), "send", f.now.Add(time.Hour)); !errors.Is(err, errStore) {
		t.Fatal("trusted shared state")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(f.config, path); err != nil {
		t.Fatal(err)
	}
	if _, err := Change("send", "remove", f.now); !errors.Is(err, errStore) {
		t.Fatal("followed state symlink")
	}
}

func TestFoldAndRetention(t *testing.T) {
	f := setup(t)
	f.now = instant(t, "2026-11-01T05:00:00Z")
	body := strings.NewReplacer("09:00", "01:30", "UTC", "America/New_York").Replace(f.body)
	writeFile(t, f.job, body)
	f.enable(t)
	first := f.now.Add(30 * time.Minute)
	r := checkRun(t, first, "success", false)
	if !r.ScheduledAt.Equal(first) {
		t.Fatal("wrong side of fold")
	}
	checkRun(t, first.Add(time.Hour), "already_attempted", false)
	// Missing credentials consume a slot, but cannot erase the newest
	// attempt or create additional exports when the history reaches its cap.
	t.Setenv("SCHEDULE_DEMO_ONLY", "")
	for day := 1; day <= maxReceipts; day++ {
		checkRun(t, first.Add(time.Hour).AddDate(0, 0, day), "profile_failed", true)
	}
	items, err := Receipts("send")
	if err != nil || len(items) != maxReceipts || !items[len(items)-1].ScheduledAt.Equal(first.Add(time.Hour).AddDate(0, 0, 1)) {
		t.Fatalf("bad retention: %d records, %v", len(items), err)
	}
	list, err := List()
	if err != nil || len(list) != 1 || list[0].LastSuccess == nil || !list[0].LastSuccess.Equal(first) ||
		list[0].LastFailure == nil || !list[0].LastFailure.ScheduledAt.Equal(*items[0].ScheduledAt) {
		t.Fatal("lost outcomes after receipt rotation", list, err)
	}
	if files, err := os.ReadDir(f.out); err != nil || len(files) != 2 {
		t.Fatal("unexpected duplicate exports", files, err)
	}
}

func TestPrivateReferenceAndPresetDrift(t *testing.T) {
	f := setup(t)
	// No provider executable is available. Inspection and enablement can
	// still succeed, and the public reference must stay out of state.
	t.Setenv("PATH", t.TempDir())
	writeFile(t, f.config, `{"connections":[{"name":"reader","secret_ref":"op://private_vault/item/field"}]}`)
	f.enable(t)
	checkRun(t, f.now.Add(time.Hour), "profile_failed", true)
	data, err := os.ReadFile(filepath.Join(f.state, "send.json"))
	if err != nil || bytes.Contains(data, []byte("private_vault")) {
		t.Fatal("leaked provider metadata", err)
	}
	writeFile(t, filepath.Join(f.reports, "review.preset.toml"), strings.Replace(preset, "first = 101", "first = 102", 1))
	checkRun(t, f.now.Add(25*time.Hour), "invalid_plan", true)
	if _, err := Review("send", "", f.now, false); !errors.Is(err, errChanged) {
		t.Fatal("unexpected saved plan after default change", err)
	}
}
