package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lealencar/lazydb/internal/audit"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/schedule"
)

func prepareScheduleExample(t *testing.T, path string) {
	t.Helper()
	saveReportSQL(t, "orders", "SELECT 1")
	run(t, "", 0, "connections", "add", "reader", "--env", "SCHEDULE_TEST_ONLY")
	dest := t.TempDir()
	if err := os.Chmod(dest, 0700); err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf("profile='reader'\nreport='orders'\nformats=['csv']\ndirectory=%q\ndaily='08:30'\nzone='UTC'\n", dest)
	if err := os.WriteFile("daily.toml", []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	if path == "schedule plan" || path == "schedule enable" {
		return
	}
	run(t, "", 0, "schedule", "enable", "dispatch", "-f", "daily.toml")
	if path == "schedule resume" || path == "schedule run" {
		run(t, "", 0, "schedule", "pause", "dispatch")
	}
}

func TestSchedulePlanAndControls(t *testing.T) {
	isolatedCLI(t)
	t.Chdir(t.TempDir())
	prepareScheduleExample(t, "schedule plan")
	t.Setenv("SCHEDULE_TEST_ONLY", "mysql://private_user:private_value@invalid:badport/db")
	auditDir := filepath.Join(t.TempDir(), "audit")
	t.Setenv(audit.Environment, auditDir)
	for _, format := range []string{"json", "table"} {
		out, _ := run(t, "ignored stdin", 0, "schedule", "plan", "dispatch", "-f", "daily.toml", "--format", format)
		for _, want := range []string{"planned", "reader", "orders", "08:30", "UTC", "15s", "csv"} {
			if !strings.Contains(out, want) {
				t.Fatalf("missing %s: %s", want, out)
			}
		}
		if strings.Contains(out, "private_") || strings.Contains(out, "SCHEDULE_TEST_ONLY") {
			t.Fatal("leaked target")
		}
	}
	if _, err := os.Stat(auditDir); !os.IsNotExist(err) {
		t.Fatal("plan wrote an audit event")
	}
	if path, err := config.Path(); err != nil {
		t.Fatal(err)
	} else if _, err := os.Stat(filepath.Join(filepath.Dir(path), "schedules")); !os.IsNotExist(err) {
		t.Fatal("plan created state")
	}
	global, _ := run(t, "", 0, "--help", "--json")
	if !strings.Contains(global, `"schedule":`) || !strings.Contains(global, "schedule receipts") {
		t.Fatal("missing schedule guide")
	}
	for _, args := range [][]string{
		{"plan", "dispatch"}, {"plan", "dispatch", "-f", "-"}, {"enable", "../bad", "-f", "daily.toml"},
		{"run", "dispatch", "--dsn", "private_url"}, {"run", "dispatch", "--demo"},
		{"run", "dispatch", "--conn", "reader"}, {"run", "dispatch", "--preset", "review"},
		{"run", "dispatch", "--param", "x=private_value"}, {"run", "dispatch", "--dry-run"},
		{"run", "dispatch", "--timeout", "private_value"}, {"enable", "dispatch", "-f", "daily.toml", "-f", "daily.toml"},
		{"list", "dispatch"}, {"list", "--format", "csv"}, {"pause"}, {"pause", "dispatch", "extra"}, {"resume", "dispatch", "-f", "daily.toml"},
		{"remove", "dispatch", "--yes"}, {"private_action", "dispatch"},
	} {
		_, msg := run(t, "", 2, append([]string{"schedule", "--json"}, args...)...)
		if !json.Valid([]byte(msg)) || strings.Contains(msg, "private_") {
			t.Fatal(msg)
		}
	}
	run(t, "", 0, "schedule", "enable", "dispatch", "-f", "daily.toml")
	run(t, "", 0, "schedule", "pause", "dispatch")
	if list, _ := run(t, "", 0, "schedule", "list", "--format", "table"); !strings.Contains(list, "dispatch paused") {
		t.Fatal(list)
	}
	run(t, "", 0, "schedule", "resume", "dispatch")
	run(t, "", 0, "schedule", "remove", "dispatch")
	run(t, "", 1, "schedule", "run", "dispatch", "--json")
	raw, err := os.ReadFile(filepath.Join(auditDir, "audit.jsonl"))
	if err != nil || !strings.Contains(string(raw), `"action":"schedule enable"`) || strings.Contains(string(raw), "private_") || strings.Contains(string(raw), "reader") || strings.Contains(string(raw), "dispatch") {
		t.Fatal("invalid audit log", err)
	}
}

func TestScheduleReceiptCLI(t *testing.T) {
	isolatedCLI(t)
	t.Chdir(t.TempDir())
	prepareScheduleExample(t, "schedule plan")
	t.Setenv("SCHEDULE_TEST_ONLY", db.DemoDSN)
	now := time.Date(2026, 10, 1, 8, 0, 0, 0, time.UTC)
	if _, err := schedule.Review("dispatch", "daily.toml", now, true); err != nil {
		t.Fatal(err)
	}
	if _, err := schedule.Run(t.Context(), "dispatch", now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SCHEDULE_TEST_ONLY", "")
	if _, err := schedule.Run(t.Context(), "dispatch", now.Add(25*time.Hour)); err == nil {
		t.Fatal("no fallback expected")
	}
	out, _ := run(t, "", 0, "schedule", "receipts", "dispatch", "--json")
	checkHelpSchema(t, readCommandHelp(t, "schedule receipts").Forms[0].Result, out, true)
	for _, want := range []string{"success", "profile_failed", `"row_count":1`, `"completeness":"complete"`} {
		if !strings.Contains(out, want) {
			t.Fatal(out)
		}
	}
	human, _ := run(t, "", 0, "schedule", "receipts", "dispatch", "--format", "table")
	if !strings.Contains(human, "dispatch success") || !strings.Contains(human, "profile_failed") || strings.Contains(human+out, "SCHEDULE_TEST_ONLY") {
		t.Fatal(human)
	}
}

func TestScheduleCalendarCLI(t *testing.T) {
	isolatedCLI(t)
	t.Chdir(t.TempDir())
	prepareScheduleExample(t, "schedule plan")
	daily, err := os.ReadFile("daily.toml")
	if err != nil {
		t.Fatal(err)
	}
	writeTiming := func(timing string) {
		t.Helper()
		if err := os.WriteFile("calendar.toml", []byte(strings.Replace(string(daily), "daily='08:30'", timing, 1)), 0600); err != nil {
			t.Fatal(err)
		}
	}
	global, _ := run(t, "", 0, "--help", "--json")
	form := readCommandHelp(t, "schedule plan").Forms[0]
	for _, tc := range []struct{ key, value string }{
		{"weekly", "Fri 09:00"}, {"monthly", "31 09:00"}, {"cron", "*/15 8-17 * * 1-5"},
	} {
		if !strings.Contains(global, tc.key) || !strings.Contains(strings.Join(form.Constraints, " "), tc.key) {
			t.Fatal("missing calendar in discovery", tc.key)
		}
		writeTiming(fmt.Sprintf("%s=%q", tc.key, tc.value))
		out, _ := run(t, "", 0, "schedule", "plan", "dispatch", "-f", "calendar.toml", "--json")
		checkHelpSchema(t, form.Result, out, true)
		checkHelpSchema(t, form.Result, strings.Replace(out, "{", `{"daily":"08:30",`, 1), false)
		var plan schedule.Plan
		if err := json.Unmarshal([]byte(out), &plan); err != nil || len(plan.NextRuns) != 3 || strings.Contains(out, `"daily"`) || !strings.Contains(out, fmt.Sprintf("%q:%q", tc.key, tc.value)) {
			t.Fatal(out, err)
		}
		human, _ := run(t, "", 0, "schedule", "plan", "dispatch", "-f", "calendar.toml", "--format", "table")
		if !strings.Contains(human, tc.key+" "+tc.value+" UTC") || strings.Count(human, "Next ") != 3 {
			t.Fatal(human)
		}
	}
	writeTiming("cron='*/15 8-17 * * 1-5'")
	t.Setenv("SCHEDULE_TEST_ONLY", db.DemoDSN)
	now := time.Date(2026, 3, 6, 8, 0, 0, 0, time.UTC)
	if _, err := schedule.Review("dispatch", "calendar.toml", now, true); err != nil {
		t.Fatal(err)
	}
	if _, err := schedule.Run(t.Context(), "dispatch", now.Add(30*time.Minute)); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SCHEDULE_TEST_ONLY", "")
	if _, err := schedule.Run(t.Context(), "dispatch", now.Add(45*time.Minute)); err == nil {
		t.Fatal("expected failed profile resolution")
	}
	for _, tc := range []struct{ action, json, human string }{
		{"list", `"last_success":"2026-03-06T08:30:00Z"`, "last success 2026-03-06T08:30:00Z"},
		{"list", `"last_failure":{"scheduled_at":"2026-03-06T08:45:00Z","status":"profile_failed"}`, "last failure profile_failed 2026-03-06T08:45:00Z"},
		{"receipts", `"first_missed_at":"2026-03-06T08:15:00Z"`, "first missed 2026-03-06T08:15:00Z"},
	} {
		args := []string{"schedule", tc.action}
		if tc.action == "receipts" {
			args = append(args, "dispatch")
		}
		out, _ := run(t, "", 0, append(args, "--json")...)
		checkHelpSchema(t, readCommandHelp(t, "schedule "+tc.action).Forms[0].Result, out, true)
		human, _ := run(t, "", 0, append(args, "--format", "table")...)
		if !strings.Contains(out, tc.json) || !strings.Contains(human, tc.human) || strings.Contains(out+human, "SCHEDULE_TEST_ONLY") {
			t.Fatal(out, human)
		}
	}
	for timing, hint := range map[string]string{"cron='* * * * *'": "5 minutes", "cron='private_input'": "five", "monthly='2 08:30'\nweekly='Sun 09:00'": "exactly one"} {
		writeTiming(timing)
		out, msg := run(t, "", 2, "schedule", "enable", "invalid", "-f", "calendar.toml", "--json")
		if out != "" || !json.Valid([]byte(msg)) || !strings.Contains(msg, hint) || strings.Contains(msg, "private_input") {
			t.Fatal(out, msg)
		}
	}
}
