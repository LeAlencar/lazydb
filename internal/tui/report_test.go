package tui

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
)

func reportApp(t *testing.T, sql string) (*Model, func(tea.Cmd), string) {
	t.Helper()
	for _, key := range []string{"HOME", "XDG_CONFIG_HOME", "APPDATA"} {
		t.Setenv(key, t.TempDir())
	}
	path, err := config.Path()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(filepath.Dir(path), "reports")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "orders.sql")
	if err := os.WriteFile(file, []byte(sql), 0600); err != nil {
		t.Fatal(err)
	}
	m, dispatch := configuredApp(t, &config.Config{History: true, Appearance: config.Appearance{RelatedPreview: new(false)}}, db.DemoDSN)
	return m, dispatch, file
}

func pickReport(t *testing.T, m *Model, dispatch func(tea.Cmd)) {
	t.Helper()
	step(m, controlKey('k'))
	typeText(m, "saved reports")
	enter := tea.KeyPressMsg{Code: tea.KeyEnter}
	list := step(m, enter)
	if list == nil || m.picker == nil || !m.picker.loading || len(m.matches()) != 0 {
		t.Fatal("listing must run in the background")
	}
	dispatch(list)
	typeText(m, "ords")
	if !strings.Contains(checkFrame(t, m, 32, 12), "orders") || len(m.matches()) != 1 {
		t.Fatal("missing filtered report")
	}
	load := step(m, enter)
	if load == nil || m.picker != nil || m.running&reportWork == 0 {
		t.Fatal("loading must run in the background")
	}
	dispatch(load)
	if m.dialog == nil || m.dialog.report == nil || m.dialog.report.stage != editingReport {
		t.Fatal("missing report form")
	}
}

func reviewReport(t *testing.T, m *Model, values ...string) {
	t.Helper()
	for i, value := range values {
		if i > 0 {
			step(m, tea.KeyPressMsg{Code: tea.KeyTab})
		}
		step(m, tea.PasteMsg{Content: value})
	}
	step(m, controlKey('p'))
	if m.dialog.report.stage != reviewingPreview || m.dialog.cancel != nil {
		t.Fatal("expected an idle preview confirmation")
	}
}

func noReportFiles(t *testing.T, paths ...string) {
	t.Helper()
	for _, path := range paths {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("unexpected report file", path, err)
		}
	}
}

func TestSavedReportDemo(t *testing.T) {
	const sql = "SELECT id, name, status FROM orders JOIN customers USING(customer_id) WHERE id >= {{first:int}} AND {{note:text}} = {{note:text}} ORDER BY id"
	m, dispatch, _ := reportApp(t, sql)
	m.production, m.profileName = true, "client"
	m.cfg.Connections = []config.Connection{{Name: "client", Env: "REPORT_DEMO", Production: true}}
	if err := config.Save(m.cfg); err != nil {
		t.Fatal(err)
	}
	typeText(m, ":")
	const draft = "SELECT 'unfinished"
	m.queryeditor.SetQuery(draft)
	before := m.queryeditor.Results()
	pickReport(t, m, dispatch)
	for _, w := range []int{32, 57, 80, 120} {
		view := checkFrame(t, m, w, 12)
		if !strings.Contains(view, "PROD") || !strings.Contains(view, "first (int)") || !strings.Contains(view, "review") {
			t.Fatal(view)
		}
	}
	dir := t.TempDir()
	csv, html := filepath.Join(dir, "顧客.csv"), filepath.Join(dir, "顧客.html")
	const note = "O'Brien, 東京 = 3"
	reviewReport(t, m, "101", note, "Name,status", csv, html)
	r := m.dialog.report
	if !slices.Equal(r.plan.options.Args, []any{int64(101), note, note}) || strings.Contains(r.plan.sql, note) {
		t.Fatal("lost typed value bindings")
	}
	enter := tea.KeyPressMsg{Code: tea.KeyEnter}
	for _, stage := range []reportStage{reviewingPreview, reviewingExport} {
		if r.stage != stage {
			t.Fatal("missing confirmation", stage)
		}
		for _, width := range []int{32, 67, 100} {
			view := checkFrame(t, m, width, 12)
			if !strings.Contains(view, "PROD") || !strings.Contains(view, "^Y") || !strings.Contains(view, "client") {
				t.Fatal(view)
			}
		}
		step(m, tea.KeyPressMsg{Code: tea.KeyEnd})
		if m.dialog.offset == 0 {
			t.Fatal("cannot scroll through production review")
		}
		step(m, tea.KeyPressMsg{Code: tea.KeyHome})
		view := checkFrame(t, m, 110, 36)
		for _, want := range []string{"SQLite", "demo", "Name,status", "SELECT id, name", "WHERE id >= ?", "顧客.csv", "顧客.html"} {
			if !strings.Contains(view, want) {
				t.Fatalf("missing %q\n%s", want, view)
			}
		}
		for _, event := range []tea.Msg{enter, tea.KeyPressMsg{Code: tea.KeyF5}, tea.PasteMsg{Content: "ctrl+y"}, controlKey('b'), tea.KeyPressMsg{Code: 'c', Text: "c"}} {
			dispatch(step(m, event))
		}
		if r.stage != stage || len(m.tabs) != 1 || m.dialog.cancel != nil {
			t.Fatal("production guard bypassed")
		}
		noReportFiles(t, csv, html)
		run := step(m, controlKey('y'))
		if run == nil || m.running&reportWork == 0 {
			t.Fatal("database work blocked input")
		}
		noReportFiles(t, csv, html)
		dispatch(run)
		if stage == reviewingPreview {
			if r.stage != reportSample || len(r.sample.Data.Rows) != reportSampleLimit || !r.sample.Data.Truncated {
				t.Fatal("expected bounded sample")
			}
			for _, w := range []int{32, 51, 80, 120} {
				view := checkFrame(t, m, w, 12)
				for _, want := range []string{"PROD", "Name,status", "truncated", "all rows", "e export"} {
					if !strings.Contains(view, want) {
						t.Fatalf("missing %q\n%s", want, view)
					}
				}
				if strings.Contains(view, "Marina") || strings.Contains(view, "paid") || strings.Contains(view, note) {
					t.Fatal("unmasked preview")
				}
			}
			if !strings.Contains(checkFrame(t, m, 80, 24), "[REDACTED]") {
				t.Fatal("missing redaction")
			}
			step(m, enter)
			if !r.sample.Detail() {
				t.Fatal("cannot inspect the masked record")
			}
			step(m, enter)
			dispatch(step(m, controlKey('y')))
			noReportFiles(t, csv, html)
			typeText(m, "e")
		}
	}
	if m.dialog == nil || m.dialog.title != "Report exported" || !strings.Contains(strings.Join(m.dialog.lines, " "), "7 rows") {
		t.Fatal("missing receipt")
	}
	for _, path := range []string{csv, html} {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		s := string(raw)
		if strings.Count(s, "[REDACTED]") != 14 || !strings.Contains(s, "107") || strings.Contains(s, "Marina") || strings.Contains(s, "paid") || strings.Contains(s, note) {
			t.Fatal("wrong full export", path)
		}
		if path == html && !strings.Contains(s, "<table") {
			t.Fatal("expected offline HTML")
		}
	}
	step(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.activePanel != panelQuery || m.queryeditor.SQL() != draft || m.queryeditor.Results() != before || m.cancelQuery != nil {
		t.Fatal("report modified editor")
	}
	typeText(m, "!")
	if m.queryeditor.SQL() != draft+"!" {
		t.Fatal("lost editor focus")
	}
	if entries, err := m.queries.Search(""); err != nil || len(entries) != 0 {
		t.Fatal("report entered persistent history", err)
	}
}

func TestSavedReportValidationAndReadOnly(t *testing.T) {
	m, dispatch, file := reportApp(t, "SELECT {{n:int}} AS id, {{memo:text}} AS memo WHERE {{n:int}} > 10")
	pickReport(t, m, dispatch)
	r := m.dialog.report
	check := func(want string) {
		t.Helper()
		dispatch(step(m, controlKey('p')))
		if r.stage != editingReport || r.plan != nil || !strings.Contains(r.problem, want) || strings.Contains(r.problem, "private") {
			t.Fatal("unsafe or missing validation", r.problem)
		}
	}
	check("Missing n")
	typeText(m, "private")
	check("Missing memo")
	step(m, controlKey('t'))
	check("invalid int")
	step(m, tea.KeyPressMsg{Code: tea.KeyUp})
	step(m, controlKey('u'))
	typeText(m, "7")
	step(m, tea.KeyPressMsg{Code: tea.KeyDown})
	step(m, tea.KeyPressMsg{Code: tea.KeyDown})
	typeText(m, "memo,")
	check("comma")
	step(m, controlKey('u'))
	reviewReport(t, m, "missing")
	dispatch(step(m, controlKey('y')))
	if r.stage != editingReport || r.plan != nil || !strings.Contains(r.problem, "masks") {
		t.Fatal("missing label accepted on empty result")
	}
	step(m, controlKey('u'))
	reviewReport(t, m, "memo")
	dispatch(step(m, controlKey('y')))
	if r.stage != reportSample || len(r.sample.Data.Rows) != 0 || !strings.Contains(checkFrame(t, m, 32, 12), "memo") {
		t.Fatal("lost empty result metadata")
	}
	typeText(m, "e")
	if r.stage != editingReport || r.plan != nil || r.sample.Data != nil || !strings.Contains(r.problem, "file") {
		t.Fatal("missing file did not invalidate preview")
	}
	step(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	for _, sql := range []string{"DELETE FROM orders", "SELECT * FROM private_driver_message"} {
		if err := os.WriteFile(file, []byte(sql), 0600); err != nil {
			t.Fatal(err)
		}
		pickReport(t, m, dispatch)
		reviewReport(t, m)
		dispatch(step(m, controlKey('y')))
		if m.dialog.report.stage != editingReport || !strings.Contains(m.dialog.report.problem, "failed") || strings.Contains(ansi.Strip(m.View().Content), "private_driver") {
			t.Fatal("unsafe preview error")
		}
		step(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	}
	if n, err := m.pool.CountRows(t.Context(), "main", "orders"); err != nil || n != 7 {
		t.Fatal("report changed data")
	}
}

func TestSavedReportCancellationCleanup(t *testing.T) {
	for _, action := range []string{"esc", "ctrl+x", "exit"} {
		t.Run(action, func(t *testing.T) {
			m, dispatch, _ := reportApp(t, "SELECT id FROM orders")
			dir := t.TempDir()
			csv, html := filepath.Join(dir, "new.csv"), filepath.Join(dir, "new.html")
			pickReport(t, m, dispatch)
			reviewReport(t, m, "", csv, html)
			dispatch(step(m, controlKey('y')))
			typeText(m, "e")
			// The shared writer calls Progress only after flushing both files.
			flushed, release := make(chan struct{}), make(chan struct{})
			m.dialog.report.plan.options.Progress = func(int) { close(flushed); <-release }
			cmd := step(m, controlKey('y'))
			done := make(chan tea.Msg, 1)
			go func() { done <- cmd() }()
			select {
			case <-flushed:
			case <-time.After(5 * time.Second):
				close(release)
				t.Fatal("writer never reported a batch")
			}
			for _, path := range []string{csv, html} {
				if info, err := os.Stat(path); err != nil || info.Size() == 0 {
					t.Error("missing in-progress output", err)
				}
			}
			if action == "exit" {
				// Simulate a writer resuming as soon as session shutdown starts.
				cancelSession, job := m.cancelSession, m.dialog.report.job
				m.cancelSession = func() {
					if job.Err() == nil {
						t.Error("workspace shut down before cancelling its active report")
					}
					cancelSession()
				}
				go func() { <-m.session.Done(); close(release) }()
				m.Close()
				noReportFiles(t, csv, html)
			} else {
				key := controlKey('x')
				if action == "esc" {
					key = tea.KeyPressMsg{Code: tea.KeyEscape}
				}
				step(m, key)
				close(release)
			}
			step(m, <-done)
			noReportFiles(t, csv, html)
			if action != "exit" && (m.dialog != nil || m.running&reportWork != 0 || m.failed&reportWork != 0) {
				t.Fatal("cancel left a prompt or activity")
			}
		})
	}
}

func TestSavedReportBackgroundAndCollision(t *testing.T) {
	m, dispatch, _ := reportApp(t, "SELECT id FROM orders")
	dir := t.TempDir()
	csv, html := filepath.Join(dir, "new.csv"), filepath.Join(dir, "exists.html")
	if err := os.WriteFile(html, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	origin := m.workspace
	m.addWorkspace("other")
	m.activate(0)
	pickReport(t, m, dispatch)
	reviewReport(t, m, "", csv, html)
	late := step(m, controlKey('y'))()
	step(m, controlKey('x'))
	if m.dialog != nil || origin.running&reportWork != 0 {
		t.Fatal("preview not cancelled")
	}
	pickReport(t, m, dispatch)
	reviewReport(t, m, "", csv, html)
	r := m.dialog.report
	for _, stage := range []reportStage{readingReport, writingReport} {
		job := step(m, controlKey('y'))
		step(m, controlKey('b'))
		typeText(m, "n")
		if m.workspace == origin || origin.running&reportWork == 0 || origin.activityLabel() != "Report running" {
			t.Fatal("report prevented tab navigation")
		}
		step(m, late)
		if r.stage != stage {
			t.Fatal("stale reply replaced newer work")
		}
		dispatch(job)
		if m.dialog != nil || m.running != 0 || origin.running&reportWork != 0 {
			t.Fatal("reply delivered to wrong tab")
		}
		if stage == readingReport {
			if !origin.unread || r.stage != reportSample {
				t.Fatal("missing background sample")
			}
			m.activate(0)
			typeText(m, "e")
		} else {
			if origin.unread || origin.failed&reportWork == 0 || !strings.Contains(r.problem, "already exists") || r.sample.Data != nil || r.plan != nil {
				t.Fatal("collision did not reset review")
			}
			m.activate(0)
		}
	}
	noReportFiles(t, csv)
	if raw, err := os.ReadFile(html); err != nil || string(raw) != "keep" {
		t.Fatal("overwrote existing file")
	}
}

func TestSavedReportChangesRequireNewPreview(t *testing.T) {
	const sql = "SELECT {{a:int}}, {{b:int}}, {{a:int}} AS n"
	m, dispatch, file := reportApp(t, sql)
	m.production = true
	csv := filepath.Join(t.TempDir(), "new.csv")
	pickReport(t, m, dispatch)
	reviewReport(t, m, "1", "2", "n", csv)
	r := m.dialog.report
	for _, stage := range []reportStage{reportSample, reviewingExport} {
		dispatch(step(m, controlKey('y')))
		if stage == reviewingExport {
			typeText(m, "e")
		}
		step(m, tea.KeyPressMsg{Code: tea.KeyTab})
		if r.stage != editingReport || r.plan != nil || r.sample.Data != nil {
			t.Fatal("editing retained preview")
		}
		typeText(m, "x")
		dispatch(step(m, controlKey('y')))
		noReportFiles(t, csv+"x", csv+"xx")
		dispatch(step(m, controlKey('p')))
	}
	dispatch(step(m, controlKey('y')))
	typeText(m, "e")
	// Driver SQL and discovery metadata still match, but binding order changed.
	if err := os.WriteFile(file, []byte("SELECT {{a:int}}, {{b:int}}, {{b:int}} AS n"), 0600); err != nil {
		t.Fatal(err)
	}
	dispatch(step(m, controlKey('y')))
	if m.dialog.report != nil || !strings.Contains(strings.Join(m.dialog.lines, " "), "changed") {
		t.Fatal("ran changed definition")
	}
	noReportFiles(t, csv+"xx")
}

func TestSavedReportTargetAndProductionCancellation(t *testing.T) {
	m, dispatch, _ := reportApp(t, "SELECT id FROM orders")
	csv := filepath.Join(t.TempDir(), "new.csv")
	m.production = true
	for _, change := range []string{"cancel preview", "cancel export", "profile", "pool", "production", "dsn", "label", "pending"} {
		m.profileName = "" // Restore the unnamed demo after the profile change case.
		pickReport(t, m, dispatch)
		reviewReport(t, m, "", csv)
		if change != "cancel preview" {
			dispatch(step(m, controlKey('y')))
			typeText(m, "e")
		}
		if strings.HasPrefix(change, "cancel") {
			step(m, tea.KeyPressMsg{Code: tea.KeyEscape})
			if m.dialog != nil || m.activePanel != panelMain {
				t.Fatal("Esc did not restore focus")
			}
			continue
		}
		switch change {
		case "profile":
			m.profileName = "other"
		case "pool":
			pool, err := db.Open(t.Context(), db.DemoDSN, true)
			if err != nil {
				t.Fatal(err)
			}
			m.pool.Close()
			m.pool = pool
		case "production":
			m.production = false
		case "dsn":
			m.dsn = "sqlite:other.db"
		case "label":
			m.statusbar.SetConnection("other", "local", 0)
		case "pending":
			cmd := step(m, controlKey('y'))
			pool, err := db.Open(t.Context(), db.DemoDSN, true)
			if err != nil {
				t.Fatal(err)
			}
			dispatch(step(m, connectionMsg{pool: pool}))
			dispatch(cmd)
		}
		dispatch(step(m, controlKey('y')))
		if m.dialog == nil || m.dialog.report != nil || !strings.Contains(strings.Join(m.dialog.lines, " "), "Target changed") {
			t.Fatal("review survived change", change)
		}
		noReportFiles(t, csv)
		step(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	}
}

func reportProfiles(t *testing.T, m *Model) {
	t.Helper()
	t.Setenv("REPORT_DEMO", db.DemoDSN)
	const profiles = `[
		{"name":"first","env":"REPORT_DEMO","required_report_masks":{"Orders":["email"]}},
		{"name":"second","env":"REPORT_DEMO","required_report_masks":{"orders":["tag"]}}
	]`
	if err := json.Unmarshal([]byte(profiles), &m.cfg.Connections); err != nil {
		t.Fatal(err)
	}
	// Keep the other profile active, independent of the report's tab.
	m.cfg.ActiveConnIndex = 1
	if err := config.Save(m.cfg); err != nil {
		t.Fatal(err)
	}
}

func TestSavedReportReviewBelongsToClient(t *testing.T) {
	m, dispatch, _ := reportApp(t, "SELECT 'contact' AS email")
	reportProfiles(t, m)
	m.clientName, m.profileName = "North", "first"
	pickReport(t, m, dispatch)
	csv := filepath.Join(t.TempDir(), "orders.csv")
	reviewReport(t, m, "", csv)
	if !strings.Contains(strings.Join(m.dialog.lines, " "), "North / first") {
		t.Fatal("review omitted the client or profile")
	}
	m.clientName = "South"
	dispatch(step(m, controlKey('y')))
	if m.dialog == nil || m.dialog.report != nil || !strings.Contains(strings.Join(m.dialog.lines, " "), "Target changed") {
		t.Fatal("review survived a change of client")
	}
	noReportFiles(t, csv)
}

func TestSavedReportRequiredMasks(t *testing.T) {
	const sql = "SELECT 'first-cell' AS email, 'second-cell' AS email, NULL AS EMAIL, 'third-cell' AS tag"
	for _, tc := range []struct {
		profile, extra, labels string
		count                  int
	}{
		{"first", "", "required: email", 2},
		{"second", "", "required: tag", 1},
		{"first", "tag", "required: email + tag", 3},
	} {
		t.Run(tc.profile+"-"+tc.extra, func(t *testing.T) {
			m, dispatch, _ := reportApp(t, sql)
			reportProfiles(t, m)
			m.profileName = tc.profile
			dir := t.TempDir()
			csv, html := filepath.Join(dir, "out.csv"), filepath.Join(dir, "out.html")
			pickReport(t, m, dispatch)
			reviewReport(t, m, tc.extra, csv, html)
			r := m.dialog.report
			checkLabels := func() {
				t.Helper()
				if !strings.Contains(strings.Join(m.dialog.lines, " "), tc.labels) {
					t.Fatal("missing required or additional masks")
				}
			}
			checkOutput := func(text string) {
				t.Helper()
				if strings.Count(text, "[REDACTED]") != tc.count ||
					strings.Contains(text, "first-cell") != (tc.count == 1) ||
					strings.Contains(text, "second-cell") != (tc.count == 1) ||
					strings.Contains(text, "third-cell") != (tc.count == 2) {
					t.Fatal("incorrect required masks")
				}
			}
			checkLabels()
			dispatch(step(m, controlKey('y')))
			if r.stage != reportSample || !r.sample.Data.IsNull(0, 2) {
				t.Fatal("missing preview or NULL")
			}
			checkOutput(strings.Join(r.sample.Data.Rows[0], "|"))
			typeText(m, "e")
			checkLabels()
			dispatch(step(m, controlKey('y')))
			if m.dialog.title != "Report exported" {
				t.Fatal("expected export receipt")
			}
			checkLabels()
			for _, path := range []string{csv, html} {
				b, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				checkOutput(string(b))
			}
		})
	}
}

func TestSavedReportChangedRules(t *testing.T) {
	for _, change := range []string{"before preview", "before export", "removed", "invalid", "in memory"} {
		t.Run(change, func(t *testing.T) {
			m, dispatch, _ := reportApp(t, "SELECT 'first-cell' AS email, 'third-cell' AS tag")
			reportProfiles(t, m)
			m.profileName = "first"
			csv := filepath.Join(t.TempDir(), "out.csv")
			pickReport(t, m, dispatch)
			reviewReport(t, m, "", csv)
			if change != "before preview" {
				dispatch(step(m, controlKey('y')))
				typeText(m, "e")
			}
			cfg := *m.cfg
			cfg.Connections = slices.Clone(m.cfg.Connections)
			cfg.Connections[0].ReportMasks = cfg.Connections[1].ReportMasks
			switch change {
			case "in memory":
				m.cfg.Connections = cfg.Connections
			case "invalid":
				path, err := config.Path()
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte("{"), 0600); err != nil {
					t.Fatal(err)
				}
			default:
				if change == "removed" {
					cfg.Connections = cfg.Connections[1:]
				}
				if err := config.Save(&cfg); err != nil {
					t.Fatal(err)
				}
			}
			dispatch(step(m, controlKey('y')))
			if m.dialog == nil || m.dialog.report != nil || !strings.Contains(strings.Join(m.dialog.lines, " "), "changed") {
				t.Fatal("retained review after mask policy change")
			}
			noReportFiles(t, csv)
		})
	}
}

func TestSavedReportRequiredMaskMissingColumn(t *testing.T) {
	m, dispatch, _ := reportApp(t, "SELECT 'other' AS tag WHERE 1 = 0")
	reportProfiles(t, m)
	m.profileName = "first"
	pickReport(t, m, dispatch)
	reviewReport(t, m, "")
	dispatch(step(m, controlKey('y')))
	r := m.dialog.report
	if r == nil || r.stage != editingReport || r.plan != nil || r.sample.Data != nil || !strings.Contains(r.problem, "Preview failed") {
		t.Fatal("missing required label must prevent preview, even with no rows")
	}
}

func TestSavedReportRequiresKnownProfile(t *testing.T) {
	m, _, _ := reportApp(t, "SELECT id FROM orders")
	reportProfiles(t, m)
	m.profileName = "lost"
	for _, profiles := range [][]config.Connection{
		nil, {{Name: "lost", Env: "REPORT_DEMO"}, {Name: "lost", Env: "REPORT_DEMO"}},
	} {
		m.cfg.Connections = profiles
		if m.openReport("orders") != nil || m.dialog == nil || m.dialog.title != "Report unavailable" {
			t.Fatal("unresolved profile must never open an unmasked report")
		}
	}
}
