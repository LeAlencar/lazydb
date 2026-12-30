package tui

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
)

func TestPalettePreferencesPinAndRecent(t *testing.T) {
	m, drive := plainApp(t, &config.Config{}, db.DemoDSN)
	key := bookmarkKeys(m, drive)
	open, pin, clear := controlKey('k'), controlKey('p'), controlKey('u')
	key(open, "Preview table SQL", pin)
	checkCues(t, m, panelMain, "^P unpin", "P > Preview table SQL", "READ ONLY")
	if m.picker.filter != "Preview table SQL" || m.dialog != nil {
		t.Fatal("pinning chose the command or cleared the search")
	}
	key(clear, "Choose columns", tea.KeyEnter)
	if m.columns == nil {
		t.Fatal("explicit choice did not open columns")
	}
	key(tea.KeyEscape, open, tea.KeyDown)
	rows := m.matches()
	if m.picker.row != 1 || rows[1].action != "preview" || rows[2].action != "columns" {
		t.Fatal("expected pinned preview then recent column chooser")
	}
	for _, size := range []tea.WindowSizeMsg{{Width: 32, Height: 12}, {Width: 80, Height: 24}, {Width: 144, Height: 44}} {
		step(m, size)
		lines := layoutRows(t, size, m.View().Content)
		layout := m.switcherSize(len(rows))
		top := (size.Height - layout.height) / 2
		t.Log("\n" + strings.Join(lines[top:top+layout.height], "\n"))
	}
	key(tea.KeyDown, pin)
	if rows = m.matches(); rows[m.picker.row].action != "columns" || len(m.palette.Recent) != 0 {
		t.Fatal("pinning a recent lost the selection or duplicated the row")
	}
	key(pin)
	if rows = m.matches(); rows[m.picker.row].action != "columns" || rows[1].action != "preview" || rows[2].action != "record" {
		t.Fatal("unpin did not recover context order")
	}
	key(tea.KeyEscape, ":", open)
	rows = m.matches()
	if rows[1].action != "preview" || rows[2].action != "complete" {
		t.Fatal("editor focus did not update remaining ranks")
	}
	key("View record")
	if len(m.matches()) != 0 {
		t.Fatal("record should be unavailable while editing")
	}
	key(controlKey('r'))
	checkCues(t, m, panelQuery, "^R reset")
	if rows = m.matches(); m.picker.row != m.current || m.picker.filter != "" || rows[1].action != "complete" || len(m.palette.Pins) != 0 {
		t.Fatal("reset did not return to current tab and original ranking")
	}
}

func TestPalettePreferencesLiveTarget(t *testing.T) {
	m, drive := plainApp(t, &config.Config{}, db.DemoDSN)
	key := bookmarkKeys(m, drive)
	open, pin := controlKey('k'), controlKey('p')
	m.production = true
	key(open, "View record", pin, tea.KeyEnter, open)
	if m.matches()[1].action != "record-field" || slices.ContainsFunc(m.matches(), func(e paletteEntry) bool { return e.commandID() == "record" }) {
		t.Fatal("view record became a command to close it")
	}
	key(tea.KeyEscape, tea.KeyEnter, ":", open, "current statement", tea.KeyEnter)
	if m.dialog == nil || m.dialog.mode != runDialog || m.hasRunningSQL() {
		t.Fatal("statement selection skipped production review")
	}
	key(tea.KeyEscape)
	m.queryeditor.SetQuery("SELECT 'changed draft'")
	for range 2 {
		key(open)
		rows := m.matches()
		if rows[1].commandID() != "statement" || m.picker.row != 0 || m.dialog != nil || m.hasRunningSQL() {
			t.Fatal("opening palette executed a recent command")
		}
		key(tea.KeyDown)
		checkCues(t, m, panelQuery, "R > Run selection", "PROD", "Review SQL before running")
		key(tea.KeyEscape)
	}
	key(open, "current statement", tea.KeyEnter)
	if m.dialog == nil || m.dialog.sql != "SELECT 'changed draft'" || m.hasRunningSQL() {
		t.Fatal("recent command reused SQL or skipped review")
	}
	key(tea.KeyEscape)
	m.addWorkspace("synthetic")
	m.pool = unicodeTab{}
	m.profileName = "新しい"
	m.tableview.SetLoading("東京", "顧客")
	m.tableview.SetData(&db.QueryResult{Columns: []string{"city"}, Rows: [][]string{{"private-cell"}}})
	m.focus(panelMain)
	key(open, tea.KeyDown)
	rows := m.matches()
	p := m.palettePreview(rows[m.picker.row])
	if rows[2].action != "record" || p.target != "東京.顧客" || p.scope != "新しい" || p.production || strings.Contains(p.target, "private") {
		t.Fatalf("stale target %+v", p)
	}
	m.tableview.SetLoading("東京", "別")
	m.invalidateCommands()
	key(tea.KeyEnter)
	if m.current != 1 || m.picker != nil || m.dialog != nil || m.hasRunningSQL() {
		t.Fatal("vanished pin retargeted Enter")
	}
}

func TestPalettePreferencesPersistence(t *testing.T) {
	dir := t.TempDir()
	for _, key := range []string{"HOME", "USERPROFILE", "APPDATA", "XDG_CONFIG_HOME"} {
		t.Setenv(key, dir)
	}
	path, err := config.Path()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"history":true,"remember_layouts":true,"connections":[]}`), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadFromPath(path)
	if err != nil || cfg.RememberPalette {
		t.Fatal("legacy config opted in", err)
	}
	cfg.History = false
	file := filepath.Join(filepath.Dir(path), "palette.json")
	m, drive := demoApp(t)
	key := bookmarkKeys(m, drive)
	key(controlKey('k'), "View record", controlKey('p'), tea.KeyEnter)
	if err := m.SavePalette(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatal("created preference file by default")
	}
	const fixture = `{"pins":["future","view-indexes","view-indexes","page-json"],"recent":["page-json","preview","private-token","preview","filter"]}`
	if err := os.WriteFile(file, []byte(fixture), 0600); err != nil {
		t.Fatal(err)
	}
	off, _ := configuredApp(t, cfg, db.DemoDSN)
	if len(off.palette.Pins)+len(off.palette.Recent) != 0 {
		t.Fatal("read preferences while disabled")
	}
	cfg.RememberPalette = true
	if err := config.SaveToPath(path, cfg); err != nil {
		t.Fatal(err)
	}
	cfg, err = config.LoadFromPath(path)
	if err != nil || !cfg.RememberPalette {
		t.Fatal("opt-in did not round-trip", err)
	}
	next, drive := configuredApp(t, cfg, db.DemoDSN)
	key = bookmarkKeys(next, drive)
	key(controlKey('k'))
	seen := map[string]bool{}
	for i, e := range next.matches()[1:] {
		id := e.commandID()
		if id == "" {
			continue
		}
		if seen[id] {
			t.Fatalf("duplicate %s", id)
		}
		seen[id] = true
		want := []string{"view-indexes", "page-json", "preview", "filter"}
		if i < len(want) && want[i] != id {
			t.Fatalf("command %d = %s", i, id)
		}
	}
	for _, e := range []paletteEntry{
		{action: "snippet", title: "private-label", value: "SELECT 'private'"},
		{action: "tab", value: "private-profile"}, {action: "table", title: "private-table"},
		{action: "appearance", value: "private-profile"}, {action: "results", value: "private-value"},
		{action: "preset", value: "private-path"}, {action: "future"}, {action: "restore", value: "private-history"},
	} {
		if e.commandID() != "" {
			t.Fatal("dynamic payload acquired an ID")
		}
		next.palette.remember(e)
	}
	key("export SQL results as CSV", tea.KeyEnter, tea.KeyEscape)
	if err := next.SavePalette(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(file)
	if err != nil || string(data) != `{"pins":["view-indexes","page-json"],"recent":["results-csv","preview","filter"]}` {
		t.Fatal(string(data), err)
	}
	if st, err := os.Stat(file); err != nil || runtime.GOOS != "windows" && st.Mode().Perm() != 0600 {
		t.Fatal("not private", err)
	}
	key(controlKey('k'), controlKey('r'))
	if err := next.SavePalette(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatal("reset left the saved order behind")
	}
}

func TestPalettePreferencesRecentLimit(t *testing.T) {
	var p palettePreferences
	for _, action := range []string{"columns", "help", "plan", "filters", "format", "sql", "plan"} {
		p.remember(paletteEntry{action: action})
	}
	if !slices.Equal(p.Recent, []string{"plan", "sql", "format", "filters", "help"}) {
		t.Fatal(p.Recent)
	}
}
