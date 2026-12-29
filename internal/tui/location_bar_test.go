package tui

import (
	"reflect"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/tui/components/sidebar"
)

func TestLocationNestedRecords(t *testing.T) {
	m, drive := configuredApp(t, &config.Config{Appearance: config.Appearance{RelatedPreview: new(false)}}, db.DemoDSN)
	key := bookmarkKeys(m, drive)
	key("Pjl")
	original := m.tableview.Bookmark()
	key("oO", tea.KeyEnter, "j")
	child := m.tableview.Bookmark()
	key(controlKey('k'), "location", tea.KeyEnter)
	if m.picker == nil || m.picker.title != "Location" || len(m.matches()) != 6 {
		t.Fatal("missing levels or nested visits")
	}
	for _, size := range []tea.WindowSizeMsg{{Width: 80, Height: 24}, {Width: 32, Height: 12}} {
		step(m, size)
		lines := layoutRows(t, size, m.View().Content)
		t.Log("\n" + strings.Join(lines, "\n"))
		if !strings.Contains(lines[0], "main.orders") || !strings.Contains(lines[0], "demo") {
			t.Fatal(lines[0])
		}
	}
	key("previousorders")
	if rows := m.matches(); len(rows) != 1 || rows[0].tab != 0 || rows[0].action != "location-visit" {
		t.Fatal("expected the original order visit")
	}
	key(tea.KeyEnter)
	if len(m.back) != 3 || !reflect.DeepEqual(original, m.tableview.Bookmark()) {
		t.Fatal("same table at a different depth did not restore the original order")
	}
	key(tea.KeyBackspace)
	if !reflect.DeepEqual(child, m.tableview.Bookmark()) {
		t.Fatal("Back lost the filtered child or pinned column")
	}
	key(tea.KeyBackspace)
	if m.tableview.TableName() != "customers" {
		t.Fatal("original path was consumed")
	}
	key(":")
	m.queryeditor.SetQuery("SELECT 'unsaved'")
	key(controlKey('b'), ".schema", tea.KeyEnter)
	if _, table := m.sidebar.SelectedTable(); m.activePanel != panelSidebar || table {
		t.Fatal("schema did not focus the heading")
	}
	key(tea.KeyBackspace)
	if m.activePanel != panelQuery || m.queryeditor.SQL() != "SELECT 'unsaved'" {
		t.Fatal("did not return to the draft")
	}
	key(controlKey('b'), ".record", tea.KeyEnter)
	if g, _ := m.tableview.Record(); m.activePanel != panelMain || !g.Detail() {
		t.Fatal("record view did not open")
	}
	key(controlKey('b'), ".table", tea.KeyEnter)
	if g, _ := m.tableview.Record(); g.Detail() {
		t.Fatal("table did not restore the grid")
	}
	key(tea.KeyBackspace)
	if g, _ := m.tableview.Record(); !g.Detail() {
		t.Fatal("Back did not restore detail")
	}
}

func TestLocationProfilesAndMouse(t *testing.T) {
	cfg := clientFixture(t)
	m, drive := startSession(t, cfg)
	key := bookmarkKeys(m, drive)
	key(":")
	m.queryeditor.SetQuery("SELECT 'north-only'")
	first := m.workspace
	click := func(x, y int) { key(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft}) }
	for _, width := range []int{32, 80, 144} {
		checkFrame(t, m, width, 18)
		bar, hits := m.workspaceBar()
		line := ansi.Strip(bar)
		if !strings.Contains(line, "PROD") || !strings.Contains(line, "Inv") || strings.Contains(line, "private-") {
			t.Fatal(line)
		}
		click(hits[0].end-1, 0)
		if m.picker == nil || !strings.Contains(m.picker.title, "PROD") {
			t.Fatal("active location was not clickable")
		}
		l := m.switcherSize(len(m.matches()))
		click((m.width-l.width)/2+4, (m.height-l.height)/2+3)
		if m.picker == nil || !m.picker.clientBrowser || m.workspace != first || len(m.tabs) != 1 {
			t.Fatal("client jump must only browse")
		}
		key(tea.KeyEscape)
	}
	key(controlKey('b'), ".profile", tea.KeyEnter)
	if m.home == nil || m.home.matches[m.home.row].value != "warehouse" || m.workspace != first {
		t.Fatal("profile jump did not select the active profile in Home")
	}
	key(tea.KeyEscape, controlKey('b'), ".client", tea.KeyEnter, "South", tea.KeyEnter, "Open local", tea.KeyEnter)
	drive(step(m, sidebar.TableSelectedMsg{Schema: "main", Table: "Inventory"}))
	second := m.workspace
	if second == first || m.profileName != "local" || m.queryeditor.SQL() != "" || len(m.back) != 0 {
		t.Fatal("same-named object crossed profile boundaries")
	}
	_, hits := m.workspaceBar()
	click(hits[0].start, 0)
	if m.workspace != first || m.picker != nil || m.activePanel != panelQuery || m.queryeditor.SQL() != "SELECT 'north-only'" {
		t.Fatal("tab switch lost draft or opened the picker")
	}
	_, hits = m.workspaceBar()
	click(hits[0].end-1, 0)
	if m.picker == nil || m.matches()[1].title != "Profile  warehouse" {
		t.Fatal("active tab click opened another target")
	}
}

func TestLocationPublicLabels(t *testing.T) {
	m, _ := demoApp(t)
	m.dsn = "sqlite:/private-target"
	m.statusbar.SetConnection("private-db", "private-host", 0)
	m.profileName = "postgres://private-user:pw@private-host"
	m.production = true
	m.tableview.SetLoading("東京\n", "受注👩‍💻\x1b[2J")
	for _, name := range []string{"", strings.Repeat("北部", 12)} {
		m.clientName = name
		for _, width := range []int{32, 68, 144} {
			step(m, tea.WindowSizeMsg{Width: width, Height: 18})
			bar, _ := m.workspaceBar()
			line := ansi.Strip(bar)
			if !strings.Contains(line, "PROD") || !strings.Contains(line, "受") || strings.Contains(line, "private") || ansi.StringWidth(line) != width {
				t.Fatal(line)
			}
			t.Log(line)
		}
	}
	m.showLocation()
	for _, e := range m.matches() {
		p := m.palettePreview(e)
		if strings.ContainsAny(e.title, "\x1b\n") || strings.Contains(e.title+p.scope+p.target, "private") {
			t.Fatal("sensitive or unescaped location")
		}
	}
}
