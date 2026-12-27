package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
)

func controlKey(code rune) tea.KeyPressMsg { return tea.KeyPressMsg{Code: code, Mod: tea.ModCtrl} }

// A command and its later response can arrive on either side of a tab switch.
func TestWorkspaceOwnsDelayedSQL(t *testing.T) {
	t.Setenv("LAZYDB_REDUCE_MOTION", "1")
	m := NewWithDSN(&config.Config{}, db.DemoDSN)
	defer func() { m.Close() }()
	step(&m, tea.WindowSizeMsg{Width: 94, Height: 30})
	origin := m.workspace
	var err error
	origin.pool, err = db.Open(t.Context(), db.DemoDSN, true)
	if err != nil {
		t.Fatal(err)
	}
	typeText(&m, ":")
	m.queryeditor.SetQuery("SELECT 'origin' AS result")
	submit := step(&m, tea.KeyPressMsg{Code: tea.KeyF5})
	step(&m, controlKey('b'))
	typeText(&m, "c")
	if m.workspace == origin || len(m.tabs) != 2 {
		t.Fatal("failed to open independent tab")
	}
	m.queryeditor.SetQuery("SELECT 'other' AS result")
	run := step(&m, submit())
	if origin.cancelQuery == nil || m.cancelQuery != nil {
		t.Fatal("F5 retargeted to another workspace")
	}
	for _, cmd := range run().(tea.BatchMsg) {
		msg := cmd().(tabMsg)
		if _, ok := msg.msg.(response); ok {
			next := step(&m, msg)
			if next == nil || origin.cancelQuery == nil || m.cancelQuery != nil {
				t.Fatal("first row must keep the background query active")
			}
			step(&m, next())
		}
	}
	if !origin.unread || origin.cancelQuery != nil {
		t.Fatal("background completion missing")
	}
	screen := ansi.Strip(m.View().Content)
	if strings.Contains(screen, "origin") || !strings.Contains(screen, "other") {
		t.Fatal("background result leaked into active editor")
	}
	step(&m, controlKey('k'))
	step(&m, tea.PasteMsg{Content: "demo"})
	step(&m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.workspace != origin || m.unread || !strings.Contains(ansi.Strip(m.View().Content), "1 row") {
		t.Fatal("picker did not restore completed result")
	}
	// Closing a tab cancels its own work. A delayed request cannot be
	// submitted to the workspace now occupying the same index.
	delayed := step(&m, tea.KeyPressMsg{Code: tea.KeyF5})
	step(&m, controlKey('b'))
	typeText(&m, "xy")
	if len(m.tabs) != 1 || origin.session.Err() == nil {
		t.Fatal("closed session is still active")
	}
	if step(&m, delayed()) != nil || m.cancelQuery != nil {
		t.Fatal("late SQL executed after close")
	}
}

func TestMouseAndZoom(t *testing.T) {
	t.Setenv("LAZYDB_MOUSE", "1")
	t.Setenv("LAZYDB_REDUCE_MOTION", "1")
	m := testApp(t)
	click := func(x, y int) tea.Cmd { return step(&m, tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft}) }
	drag := func(x, y int) {
		step(&m, tea.MouseMotionMsg{X: x, Y: y, Button: tea.MouseLeft})
		step(&m, tea.MouseReleaseMsg{X: x, Y: y, Button: tea.MouseLeft})
	}
	if m.View().MouseMode != tea.MouseModeCellMotion {
		t.Fatal("mouse disabled")
	}
	cmd := click(8, 3)
	if cmd == nil {
		t.Fatal("explorer click ignored")
	}
	item, ok := m.sidebar.SelectedTable()
	if !ok || item.Table != "customers" {
		t.Fatal("wrong explorer row")
	}
	click(m.leftWidth(), 4)
	drag(31, 5)
	if m.leftWidth() != 31 {
		t.Fatal("drag did not resize explorer")
	}
	m.tableview.SetLoading("public", "customers")
	m.tableview.SetData(&db.QueryResult{Columns: []string{"id"}, Rows: [][]string{{"10"}, {"20"}}})
	click(33, 4)
	if m.activePanel != panelMain || !strings.Contains(ansi.Strip(m.View().Content), "row 2/2") {
		t.Fatal("grid click lost", m.activePanel, ansi.Strip(m.View().Content))
	}
	step(&m, tea.MouseWheelMsg{X: 38, Y: 6, Button: tea.MouseWheelUp})
	if !strings.Contains(ansi.Strip(m.View().Content), "row 1/2") {
		t.Fatal("scroll missed data")
	}
	typeText(&m, ":")
	top, _ := m.panelHeights()
	click(42, top+1)
	drag(42, 8)
	if _, q := m.panelHeights(); q != 15 {
		t.Fatalf("editor height %d", q)
	}
	step(&m, controlKey('b'))
	typeText(&m, "z")
	if top, _ := m.panelHeights(); top != 0 {
		t.Fatal("zoom")
	}
}

func TestSwitcherAndTabsFit(t *testing.T) {
	t.Setenv("LAZYDB_MOUSE", "1")
	m := testApp(t)
	defer func() { m.Close() }()
	for range 11 {
		m.addWorkspace("unused")
	}
	for _, size := range [][2]int{{32, 12}, {48, 18}, {80, 24}, {120, 40}} {
		step(&m, tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		step(&m, controlKey('k'))
		for _, line := range strings.Split(m.View().Content, "\n") {
			if ansi.StringWidth(line) > m.width {
				t.Fatalf("switcher overflow %d %q", m.width, ansi.Strip(line))
			}
		}
		step(&m, tea.KeyPressMsg{Code: tea.KeyEscape})
	}
	_, hits := m.workspaceBar()
	step(&m, tea.MouseClickMsg{X: hits[0].start, Y: 0, Button: tea.MouseLeft})
	if m.current != hits[0].index {
		t.Fatal("wrong visible tab")
	}
}

func TestPaletteTargetsTablesAndCommands(t *testing.T) {
	t.Setenv("LAZYDB_REDUCE_MOTION", "1")
	m := testApp(t)
	step(&m, controlKey('k'))
	typeText(&m, "cstm")
	matches := m.matches()
	if len(matches) != 1 || matches[0].table.Table != "customers" || matches[0].table.Schema != "public" {
		t.Fatalf("unexpected matches %v", matches)
	}
	step(&m, controlKey('u'))
	typeText(&m, "sql")
	step(&m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.picker != nil || m.activePanel != panelQuery {
		t.Fatal("failed to focus editor")
	}
	typeText(&m, "select 1")
	step(&m, controlKey('k'))
	step(&m, tea.PasteMsg{Content: "no such command"})
	if len(m.matches()) != 0 {
		t.Fatal("unexpected match")
	}
	step(&m, tea.KeyPressMsg{Code: tea.KeyEscape})
	cmd := step(&m, tea.KeyPressMsg{Code: tea.KeyF5})
	if cmd == nil || !strings.Contains(ansi.Strip(m.queryeditor.View()), "select 1") {
		t.Fatal("palette changed SQL draft")
	}
}

func TestWorkspaceAppearance(t *testing.T) {
	off := false
	cfg := config.Config{Appearance: config.Appearance{Theme: "terminal", RelatedPreview: &off, Mouse: &off, Icons: &off, SidebarWidth: 28, ReducedMotion: true}}
	m := NewWithDSN(&cfg, db.DemoDSN)
	defer m.Close()
	step(&m, tea.WindowSizeMsg{Width: 100, Height: 28})
	if m.leftWidth() != 28 || m.View().MouseMode != tea.MouseModeNone || !m.manualTheme || m.relatedPreview || strings.Contains(m.View().Content, "▞") {
		t.Fatal("preferences ignored")
	}
	typeText(&m, "b")
	if m.leftWidth() != 0 || m.animating {
		t.Fatal("motion preferences ignored")
	}
	typeText(&m, "b")
	step(&m, tea.WindowSizeMsg{Width: 65, Height: 20})
	if m.leftWidth() != 0 {
		t.Fatal("custom width broke compact mode")
	}
}
