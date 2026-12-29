package tui

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/export"
	"github.com/lealencar/lazydb/internal/receipts"
	"github.com/lealencar/lazydb/internal/schedule"
)

func keepCenterReceipt(t *testing.T, profile, report string, rows int) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), fmt.Sprintf("private-%d.csv", rows))
	if err := os.WriteFile(file, []byte("private-cell"), 0600); err != nil {
		t.Fatal(err)
	}
	result := export.Summary{Files: []string{file}, RowCount: rows, Truncated: true, Metadata: &export.Metadata{
		Scope: "query_result", Completeness: "incomplete", OutputTruncated: true, MaskedColumns: []int{0, 2},
	}}
	if err := receipts.Save(t.Context(), 20, profile, profile == "", report, result, map[string]string{file: "csv"}, nil); err != nil {
		t.Fatal(err)
	}
	return file
}

func TestReportCenterLoadingAndFocus(t *testing.T) {
	m, drive := plainApp(t, &config.Config{}, db.DemoDSN)
	key := bookmarkKeys(m, drive)
	key(":")
	m.queryeditor.SetQuery("SELECT 'private-draft'")
	before := m.queryeditor.Results()
	path, err := config.Path()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(path)
	key(controlKey('k'), "report center")
	checkCues(t, m, panelQuery, "Report Center", "Browse local outcomes")
	load := step(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if load == nil || m.picker == nil || !m.picker.loading {
		t.Fatal("metadata read blocked the event loop")
	}
	key(tea.KeyTab, tea.PasteMsg{Content: "cafe\u0301"}, tea.KeyBackspace)
	checkCues(t, m, panelQuery, "[Receipts]", "Loading", "/ caf_")
	drive(load)
	key(controlKey('u'))
	checkCues(t, m, panelQuery, "No retained receipts", "--keep-receipts")
	key(tea.KeyRight)
	checkCues(t, m, panelQuery, "Schedules need a profile")
	key(tea.KeyTab)
	checkCues(t, m, panelQuery, "No saved templates")
	for _, name := range []string{"report-history", "schedules", "reports"} {
		noReportFiles(t, filepath.Join(dir, name))
	}
	key(tea.PasteMsg{Content: strings.Repeat("東京", 50)}, controlKey('u'), tea.KeyEscape)
	if m.picker != nil || m.activePanel != panelQuery || m.queryeditor.Results() != before ||
		m.queryeditor.SQL() != "SELECT 'private-draft'" || m.hasRunningSQL() || m.running&searchWork != 0 {
		t.Fatal("center altered editor state")
	}
}

func TestReportCenterClientReviewAndPaths(t *testing.T) {
	cfg := clientFixture(t)
	cfg.History = false // SQL history and opt-in report receipts are independent.
	cfg.Clients[0].Reports[0].Label = "Café 東京"
	cfg.Clients[1].Reports = append(cfg.Clients[1].Reports, config.ClientResource{Name: "north-sales", Label: "Other client label"})
	if err := json.Unmarshal([]byte(`{"required_report_masks":{"north-sales":["private-mask"]}}`), &cfg.Connections[0]); err != nil {
		t.Fatal(err)
	}
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	keepCenterReceipt(t, "warehouse", "north-sales", 2)
	keepCenterReceipt(t, "warehouse", "south-sales", 998)
	keepCenterReceipt(t, "local", "north-sales", 999)
	keepCenterReceipt(t, "", "north-sales", 997)
	m, drive := startSession(t, cfg)
	key := bookmarkKeys(m, drive)
	before, focus := m.currentTable(), m.activePanel
	key(controlKey('k'), "report center", tea.KeyEnter)
	check := func(want ...string) {
		t.Helper()
		frame := checkFrame(t, m, 110, 25)
		for _, word := range want {
			if !strings.Contains(frame, word) {
				t.Fatalf("missing %q\n%s", word, frame)
			}
		}
		for _, word := range []string{"South", "south-sales", "Other client label", "998 rows", "999 rows", "997 rows", "private-", "template-literal", "SELECT"} {
			if strings.Contains(frame, word) {
				t.Fatalf("exposed %q\n%s", word, frame)
			}
		}
	}
	check("PROD", "North / warehouse", "Café 東京", "north-sales", "required masks 1", "2 rows · incomplete", "Masks  [0 2]")
	key(tea.PasteMsg{Content: "cafe\u0301 東京"}, tea.KeyTab)
	check("[Receipts]", "1/1", "#1", "CSV", "^P paths")
	if view := checkFrame(t, m, 32, 12); !strings.Contains(view, "^P paths") || !strings.Contains(view, "incomplete") || !strings.Contains(view, "[0 2]") {
		t.Fatal(view)
	}
	key(controlKey('d'))
	check("Report details", "incomplete")
	key(tea.KeyEscape, controlKey('y'), tea.KeyF5)
	if m.dialog != nil || m.hasRunningSQL() {
		t.Fatal("center accepted an execution key")
	}
	late := step(m, controlKey('p'))()
	key(tea.KeyEscape)
	drive(step(m, late))
	check("[Receipts]")
	key(controlKey('p'))
	if frame := checkFrame(t, m, 110, 25); !strings.Contains(frame, "private-2.csv") || !strings.Contains(frame, "available") || strings.Contains(frame, "private-cell") {
		t.Fatal("wrong reveal", frame)
	}
	key(tea.KeyEscape)
	check("[Receipts]")
	key(tea.KeyEnter)
	if m.dialog == nil || m.dialog.report == nil || m.dialog.report.stage != editingReport ||
		!m.dialog.report.target.production || !slices.Equal(m.dialog.report.required, []string{"private-mask"}) ||
		m.dialog.report.name != "north-sales" || m.dialog.report.plan != nil || m.hasRunningSQL() {
		t.Fatal("lost production or mask review")
	}
	key(tea.KeyEscape)
	check("[Receipts]", "1/1", "#1")
	key(tea.KeyEscape)
	if m.picker != nil || m.currentTable() != before || m.activePanel != focus {
		t.Fatal("did not restore table focus")
	}
	cfg.Clients[0].Name = "Renamed"
	key(controlKey('k'), "report center", tea.KeyEnter)
	if m.picker != nil || m.dialog == nil || !strings.Contains(m.dialog.lines[0], "Profile changed") {
		t.Fatal("pinned tab browsed reassigned history")
	}
}

func TestReportCenterStableSelectionAndStaleResponses(t *testing.T) {
	m, drive, _ := reportApp(t, "SELECT 1")
	key := bookmarkKeys(m, drive)
	keepCenterReceipt(t, "", "orders", 1)
	keepCenterReceipt(t, "", "orders", 2)
	key(controlKey('k'), "report center", tea.KeyEnter, tea.KeyTab, tea.KeyEnd)
	selected := func(id int64) {
		t.Helper()
		if m.picker == nil || m.picker.center == nil || m.picker.loading || m.picker.center.Selected() == nil ||
			m.picker.center.Selected().Receipt == nil || m.picker.center.Selected().Receipt.ID != id {
			t.Fatalf("lost receipt #%d\n%s", id, checkFrame(t, m, 80, 20))
		}
	}
	selected(1)
	obsolete := step(m, controlKey('r'))()
	keepCenterReceipt(t, "", "orders", 3)
	refresh := step(m, controlKey('r'))
	key("order", tea.KeyEnter)
	if m.dialog != nil {
		t.Fatal("opened stale item during refresh")
	}
	drive(refresh)
	drive(step(m, obsolete))
	selected(1)
	if !strings.Contains(checkFrame(t, m, 32, 12), "3/3") {
		t.Fatal("stale refresh replaced data")
	}
	key(tea.KeyLeft, tea.KeyRight)
	selected(1)
	key(tea.KeyPgUp)
	selected(3)
	key(tea.KeyPgDown)
	selected(1)
	key(controlKey('u'), "private-1.csv")
	if !strings.Contains(checkFrame(t, m, 32, 12), "No matches") {
		t.Fatal("search indexed private filenames")
	}
	key(controlKey('u'))
	selected(1)
	if _, err := receipts.Clear(t.Context()); err != nil {
		t.Fatal(err)
	}
	key(controlKey('p'))
	if !strings.Contains(checkFrame(t, m, 80, 24), "Receipt unavailable") {
		t.Fatal("cleared receipt still revealed")
	}
	key(tea.KeyEscape)
	abandoned := step(m, controlKey('r'))()
	key(tea.KeyEscape, controlKey('k'), "report center", tea.KeyEnter)
	drive(step(m, abandoned))
	if m.picker.center.Selected().Report != "orders" {
		t.Fatal("abandoned request replaced new selection")
	}
	delayed := step(m, controlKey('r'))()
	m.production = !m.production
	drive(step(m, delayed))
	if m.picker != nil || m.running&searchWork != 0 {
		t.Fatal("target change retained stale center")
	}
}

func TestReportCenterScheduleOutcome(t *testing.T) {
	cfg := clientFixture(t)
	cfg.Connections[0].Production = false
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	path, err := config.Path()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(path)
	if err := os.WriteFile(filepath.Join(dir, "reports", "stock.sql"), []byte("SELECT Kind FROM Inventory"), 0600); err != nil {
		t.Fatal(err)
	}
	out := t.TempDir()
	if err := os.Chmod(out, 0700); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 1, 1, 8, 0, 0, 0, time.UTC)
	for _, profile := range []string{"warehouse", "local"} {
		plan := fmt.Sprintf("profile=%q\nreport='stock'\nformats=['csv']\ndaily='09:00'\nzone='UTC'\ndirectory=%q\nlimit=1\n", profile, out)
		input := filepath.Join(dir, "job.toml")
		if err := os.WriteFile(input, []byte(plan), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := schedule.Review(profile+"-job", input, now, true); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := schedule.Run(t.Context(), "warehouse-job", now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := schedule.Change("warehouse-job", "pause", now); err != nil {
		t.Fatal(err)
	}
	m, drive := startSession(t, cfg)
	key := bookmarkKeys(m, drive)
	key(controlKey('k'), "report center", tea.KeyEnter, "stock")
	if frame := checkFrame(t, m, 85, 24); !strings.Contains(frame, "warehouse-job · success") || !strings.Contains(frame, "incomplete") {
		t.Fatal("missing latest schedule on template", frame)
	}
	key(tea.KeyLeft)
	if frame := checkFrame(t, m, 100, 24); !strings.Contains(frame, "paused · success") || !strings.Contains(frame, "1 row · incomplete") ||
		strings.Contains(frame, out) || strings.Contains(frame, "local-job") {
		t.Fatal(frame)
	}
	key(tea.KeyEnter)
	if m.dialog == nil || m.dialog.report == nil || m.dialog.report.stage != editingReport || m.dialog.report.name != "stock" {
		t.Fatal("expected fresh template review")
	}
	key(tea.KeyEscape, tea.KeyEscape)
	jobs, err := schedule.ForProfile(t.Context(), "warehouse")
	if err != nil || len(jobs) != 1 || jobs[0].Status != "paused" {
		t.Fatal("browsing changed schedule", err)
	}
	if files, err := os.ReadDir(out); err != nil || len(files) != 1 {
		t.Fatal("browsing wrote an export", err)
	}
}

func TestReportCenterOfflineAndUnavailableHistory(t *testing.T) {
	m, drive, file := reportApp(t, "SELECT {{count:int}}, 'private-literal'")
	m.discardCatalog()
	m.pool.Close()
	m.pool = nil
	// A private store must be a directory. The error must not disclose
	// anything about the path or prevent independent template discovery.
	store := filepath.Join(filepath.Dir(filepath.Dir(file)), "report-history")
	if err := os.WriteFile(store, nil, 0600); err != nil {
		t.Fatal(err)
	}
	key := bookmarkKeys(m, drive)
	key(controlKey('k'), "report center", tea.KeyEnter, tea.KeyTab)
	if view := checkFrame(t, m, 32, 12); !strings.Contains(view, "History unavailable") || !strings.Contains(view, "Ctrl+R") {
		t.Fatal(view)
	}
	key(tea.KeyLeft, tea.KeyEnter)
	if view := checkFrame(t, m, 85, 24); !strings.Contains(view, "count · int") || strings.Contains(view, "private-literal") || m.dialog.report != nil {
		t.Fatal("expected offline parameters", view)
	}
	key(tea.KeyEscape, tea.KeyEscape)
	if err := os.Remove(store); err != nil {
		t.Fatal(err)
	}
	keepCenterReceipt(t, "", "", 7)
	key(controlKey('k'), "report center", tea.KeyEnter, tea.KeyTab, tea.KeyEnter)
	if m.dialog == nil || m.dialog.mode != reportCenterDialog || !strings.Contains(checkFrame(t, m, 85, 24), "Ad hoc") {
		t.Fatal("ad hoc receipt should offer details only")
	}
}
