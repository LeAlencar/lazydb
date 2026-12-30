package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/reporttemplate"
	"github.com/lealencar/lazydb/internal/schedule"
)

func TestTemplateVersionReview(t *testing.T) {
	const original = "SELECT {{note:text}} AS label, {{n:int}} AS n\n-- 東京"
	const replacement = "SELECT {{note:date}} AS label, {{flag:bool}} AS flag"
	m, drive, path := reportApp(t, original)
	m.cfg.Connections = []config.Connection{{Name: "reader", Env: "VERSION_DEMO_ONLY"}}
	if err := config.Save(m.cfg); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(path)
	out := t.TempDir()
	if err := os.Chmod(out, 0700); err != nil {
		t.Fatal(err)
	}
	preset := "report='orders'\nformats=['csv']\nmask=['label']\ndefaults={note='private-default',n=5}\n"
	if err := os.WriteFile(filepath.Join(dir, "daily.preset.toml"), []byte(preset), 0600); err != nil {
		t.Fatal(err)
	}
	job := filepath.Join(dir, "job.toml")
	if err := os.WriteFile(job, []byte(fmt.Sprintf("profile='reader'\npreset='daily'\ndaily='09:00'\nzone='UTC'\ndirectory=%q\n", out)), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := schedule.Review("dispatch", job, time.Now(), true); err != nil {
		t.Fatal(err)
	}
	key := bookmarkKeys(m, drive)
	key(":")
	m.queryeditor.SetQuery("SELECT 'private-draft'")
	before := m.queryeditor.Results()
	pool := m.pool
	m.pool = nil
	defer func() { m.pool = pool }()
	chooseTemplateEdit(t, m, drive, "orders")
	key(controlKey('g'), tea.PasteMsg{Content: replacement}, controlKey('p'))
	if view := checkFrame(t, m, 100, 28); !strings.Contains(view, "History off") || !strings.Contains(view, "Presets  daily") || !strings.Contains(view, "Schedules  dispatch") || strings.Contains(view, "private-default") {
		t.Fatal(view)
	}
	key("h", tea.KeyTab, controlKey('p'))
	if m.dialog.keepVersion {
		t.Fatal("retention opt-in leaked into a fresh review")
	}
	key("h")
	if view := checkFrame(t, m, 32, 12); !strings.Contains(view, "History ON") || !strings.Contains(view, "^Y replace") {
		t.Fatal(view)
	}
	key(tea.KeyF5, tea.KeyEnter, tea.PasteMsg{Content: "ctrl+y"})
	noReportFiles(t, filepath.Join(dir, ".versions"))
	key(controlKey('y'))
	raw, err := os.ReadFile(filepath.Join(dir, ".versions", "orders.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"private-default", "private-draft", "VERSION_DEMO_ONLY", "reader", "dispatch", out, "{{flag:bool}}"} {
		if strings.Contains(string(raw), secret) {
			t.Fatal("history leaked unrelated metadata, defaults or bindings")
		}
	}
	key(controlKey('k'), "versions", tea.KeyEnter, "orders", tea.KeyEnter)
	if m.dialog == nil || m.dialog.versions == nil {
		t.Fatal("no version review", m.View().Content)
	}
	key("r", controlKey('y'))
	if m.dialog.versions.confirm != "" {
		t.Fatal("skipped review on a short screen")
	}
	view := checkFrame(t, m, 100, 34)
	for _, want := range []string{"Presets  daily", "Schedules  dispatch", "- note (date)", "+ note (text)", "+ n (int)", "- flag (bool)", "- SELECT {{note:date}}", "+ SELECT {{note:text}}", "東京", "r restore"} {
		if !strings.Contains(view, want) {
			t.Fatal("missing", want, view)
		}
	}
	for _, secret := range []string{"private-default", "private-draft", out} {
		if strings.Contains(view, secret) {
			t.Fatal("review exposed unrelated data")
		}
	}
	key(controlKey('y'), tea.KeyF5, tea.KeyEnter, "r", tea.KeyEscape)
	if current, err := reporttemplate.OpenDraft("orders"); err != nil || current.SQL != replacement {
		t.Fatal("unconfirmed restore", err)
	}
	key(tea.KeyEnd, "r", "h")
	if view := checkFrame(t, m, 32, 12); !strings.Contains(view, "^Y restore") || !strings.Contains(view, "History ON") {
		t.Fatal(view)
	}
	key(controlKey('y'))
	if current, err := reporttemplate.OpenDraft("orders"); err != nil || current.SQL != original {
		t.Fatal("wrong restored source", err)
	}
	key(controlKey('k'), "versions", tea.KeyEnter, "orders", tea.KeyEnter, tea.KeyTab)
	if view := checkFrame(t, m, 64, 20); !strings.Contains(view, "Version 2/2") || !strings.Contains(view, "Parameter changes  none") {
		t.Fatal(view)
	}
	key(controlKey('d'), tea.KeyEscape)
	if h, err := reporttemplate.OpenHistory("orders"); err != nil || h.Len() != 2 {
		t.Fatal("unconfirmed deletion", err)
	}
	key(controlKey('d'), controlKey('y'), "!")
	noReportFiles(t, filepath.Join(dir, ".versions", "orders.json"))
	if m.activePanel != panelQuery || m.dialog != nil || m.queryeditor.SQL() != "SELECT 'private-draft'!" || m.queryeditor.Results() != before || m.hasRunningSQL() {
		t.Fatal("lost focus or executed SQL")
	}
	if entries, err := m.queries.Search(""); err != nil || len(entries) != 0 {
		t.Fatal("entered SQL history", err)
	}
	if files, err := os.ReadDir(out); err != nil || len(files) != 0 {
		t.Fatal("review ran a schedule", err)
	}
}

func TestTemplateVersionStaleReview(t *testing.T) {
	m, drive, path := reportApp(t, "SELECT 1")
	d, err := reporttemplate.OpenDraft("orders")
	if err != nil {
		t.Fatal(err)
	}
	d.SQL = "SELECT 2"
	if err := d.SaveVersion(t.Context()); err != nil {
		t.Fatal(err)
	}
	key := bookmarkKeys(m, drive)
	open := func() { key(controlKey('k'), "versions", tea.KeyEnter, "orders", tea.KeyEnter) }
	open()
	key(tea.KeyEnd, "r")
	save := step(m, controlKey('y'))
	if save == nil {
		t.Fatal("restore did not run in a worker")
	}
	if err := os.WriteFile(path, []byte("SELECT 3"), 0600); err != nil {
		t.Fatal(err)
	}
	drive(save)
	if view := checkFrame(t, m, 80, 24); !strings.Contains(view, "changed") {
		t.Fatal("stale edit unreported", view)
	}
	if current, err := reporttemplate.OpenDraft("orders"); err != nil || current.SQL != "SELECT 3" {
		t.Fatal("lost concurrent edit", err)
	}
	key(tea.KeyEscape)
	if err := os.Rename(path, path+".moved"); err != nil {
		t.Fatal(err)
	}
	open()
	key(tea.KeyEnd, "r", controlKey('y'))
	if view := checkFrame(t, m, 80, 20); !strings.Contains(view, "Restore unavailable") || !strings.Contains(view, "SELECT 1") {
		t.Fatal(view)
	}
	key(controlKey('d'), controlKey('y'))
	noReportFiles(t, path, filepath.Join(filepath.Dir(path), ".versions", "orders.json"))
}

func TestTemplateVersionDiffEscapesControls(t *testing.T) {
	diff := strings.Join(versionDiff("SELECT 1\n-- before\n-- done", "SELECT 1\n-- after\x1b[2J\n-- done"), "\n")
	if !strings.Contains(diff, "  SELECT 1\n- -- before\n+ -- after␛[2J\n  -- done") || strings.ContainsRune(diff, '\x1b') {
		t.Fatal(diff)
	}
}
