package tui

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
)

func activityApp(t *testing.T) *Model {
	t.Helper()
	m, _ := configuredApp(t, &config.Config{Appearance: config.Appearance{RelatedPreview: new(false)}}, db.DemoDSN)
	m.addWorkspace("other")
	m.activate(0)
	return m
}

func checkActivity(t *testing.T, m *Model, w *workspace, want string) {
	t.Helper()
	if got := ansi.Strip(w.indicator(m.workspace == w)); got != want {
		t.Fatalf("marker %q, want %q (activity %+v)", got, want, w.tabActivity)
	}
}

// Run the demo reads but choose the order in which their replies arrive.
// The renderer can include spinner or terminal probe commands in the batch.
func tabReplies(cmd tea.Cmd) []tabMsg {
	var replies []tabMsg
	switch event := cmd().(type) {
	case tea.BatchMsg:
		for _, c := range event {
			replies = append(replies, tabReplies(c)...)
		}
	case tabMsg:
		if _, ok := event.msg.(response); ok {
			replies = append(replies, event)
		}
	}
	return replies
}

func loadReplies(t *testing.T, m *Model, table string, refresh bool) map[tabWork]tabMsg {
	t.Helper()
	cmd := bind(m.workspace, m.loadTable("main", table, 0, refresh))
	replies := make(map[tabWork]tabMsg)
	for _, event := range tabReplies(cmd) {
		r := event.msg.(response)
		switch r.msg.(type) {
		case tableMsg:
			replies[pageWork] = event
		case metadataMsg:
			replies[metadataWork] = event
		case totalRowsMsg:
			replies[countWork] = event
		}
	}
	return replies
}

func TestTabActivityOverlappingLoads(t *testing.T) {
	m := activityApp(t)
	origin := m.workspace
	original := loadReplies(t, m, "orders", true)
	page := loadReplies(t, m, "orders", false)
	m.activate(1)
	for _, event := range []tabMsg{original[pageWork], page[pageWork], original[countWork]} {
		step(m, event)
		checkActivity(t, m, origin, "◌")
		if origin.unread || m.running != 0 {
			t.Fatal("intermediate reply marked a tab unread or busy")
		}
	}
	if origin.running != metadataWork {
		t.Fatal("changing pages cancelled metadata or left an extra request")
	}
	step(m, controlKey('k'))
	if !strings.Contains(ansi.Strip(m.View().Content), "Metadata running") {
		t.Fatal("palette did not name the outstanding operation")
	}
	if step(m, original[metadataWork]) != nil {
		t.Fatal("tab scheduled work after the last reply")
	}
	checkActivity(t, m, origin, "◆")
	if !strings.Contains(ansi.Strip(m.View().Content), "Unread") {
		t.Fatal("cached palette missed completion")
	}
	step(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	m.activate(0)
	checkActivity(t, m, origin, "●")
	if m.unread || step(m, tabMsg{origin, spinner.TickMsg{}}) != nil {
		t.Fatal("active idle tab retained unread state or scheduled a tick")
	}
}

func TestTabActivitySupersededSelectionAndMetadataFailure(t *testing.T) {
	m := activityApp(t)
	origin := m.workspace
	old := loadReplies(t, m, "orders", true)
	m.skipCount = true
	current := loadReplies(t, m, "customers", true)
	m.activate(1)
	for _, stale := range old {
		step(m, stale)
	}
	if origin.running != pageWork|metadataWork || origin.unread {
		t.Fatalf("superseded replies or skipped count affected new load: %+v", origin.tabActivity)
	}
	step(m, tabMsg{origin, response{origin.selection, metadataMsg{linkErr: errors.New("unavailable")}}})
	checkActivity(t, m, origin, "◌")
	step(m, current[pageWork])
	checkActivity(t, m, origin, "!")
	if origin.unread || origin.activityLabel() != "Metadata failed" {
		t.Fatal("successful page masked failed metadata")
	}
	m.activate(0)
	checkActivity(t, m, origin, "!")
	for _, event := range loadReplies(t, m, "customers", true) {
		step(m, event)
	}
	checkActivity(t, m, origin, "●")
	m.focus(panelSidebar)
	refresh := step(m, tea.KeyPressMsg{Code: 'r'})
	if m.running != schemaWork || step(m, tea.KeyPressMsg{Code: 'r'}) != nil {
		t.Fatal("schema refresh was not coalesced")
	}
	late := tabReplies(refresh)[0]
	m.closeCurrent()
	if step(m, late) != nil || m.running != 0 || m.unread {
		t.Fatal("closed tab's schema reply affected the replacement")
	}
}

func TestTabActivitySQLCancelAndFailure(t *testing.T) {
	m := activityApp(t)
	origin := m.workspace
	load := loadReplies(t, m, "customers", true)
	typeText(m, ":")
	run := startSQL(t, m, "SELECT 'cancelled'")
	m.activate(1)
	next := step(m, run())
	if next == nil || origin.unread {
		t.Fatal("partial SQL result was reported as a completion")
	}
	late := next()
	m.activate(0)
	step(m, controlKey('x'))
	if m.running != pageWork|metadataWork|countWork {
		t.Fatal("SQL cancellation affected table requests")
	}
	for _, event := range load {
		step(m, event)
	}
	checkActivity(t, m, origin, "●")
	m.activate(1)
	step(m, late)
	step(m, tabMsg{origin, response{origin.session, relatedMsg{}}})
	step(m, tabMsg{origin, response{origin.session, historyResult{}}})
	checkActivity(t, m, origin, "○")
	m.activate(0)
	run = startSQL(t, m, "SELECT * FROM missing_table")
	m.activate(1)
	checkActivity(t, m, origin, "◌")
	step(m, run())
	checkActivity(t, m, origin, "!")
	if origin.unread || m.failed != 0 {
		t.Fatal("failure leaked into unread or the active tab")
	}
}

func TestTabActivitySearchOwnership(t *testing.T) {
	m := activityApp(t)
	origin := m.workspace
	step(m, controlKey('k'))
	old := step(m, tea.PasteMsg{Content: "#order"})
	step(m, controlKey('u'))
	checkActivity(t, m, origin, "●")
	search := step(m, tea.PasteMsg{Content: "city"})
	p := m.picker
	step(m, controlKey('b'))
	typeText(m, "n")
	if m.workspace == origin || m.picker != nil {
		t.Fatal("search trapped navigation or moved to the other tab")
	}
	step(m, controlKey('k'))
	other := m.picker
	step(m, old())
	checkActivity(t, m, origin, "◌")
	step(m, search())
	checkActivity(t, m, origin, "◆")
	if m.picker != other || p.loading || len(p.source) == 0 || m.unread {
		t.Fatal("catalog results reached the wrong picker")
	}
	step(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	m.activate(0)
	if m.picker != p || m.unread {
		t.Fatal("switch did not restore the search")
	}
	late := step(m, tea.PasteMsg{Content: "more"})
	step(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	m.activate(1)
	step(m, late())
	checkActivity(t, m, origin, "○")
}

func TestTabActivityExport(t *testing.T) {
	m := activityApp(t)
	origin := m.workspace
	path := filepath.Join(t.TempDir(), "顧客.csv")
	for _, want := range []string{"◆", "!"} {
		m.startExport("page", "csv")
		step(m, tea.PasteMsg{Content: path})
		if m.running != 0 {
			t.Fatal("path prompt counted as an export")
		}
		step(m, tea.KeyPressMsg{Code: tea.KeyEnter})
		save := step(m, controlKey('y'))
		_, hits := m.workspaceBar()
		step(m, tea.MouseClickMsg{X: hits[1].start, Y: 0, Button: tea.MouseLeft})
		if m.workspace == origin || m.dialog != nil {
			t.Fatal("export did not stay on its own tab")
		}
		checkActivity(t, m, origin, "◌")
		step(m, save())
		checkActivity(t, m, origin, want)
		if m.dialog != nil || origin.dialog == nil || origin.dialog.mode != messageDialog {
			t.Fatal("export notification reached wrong tab")
		}
		m.activate(0)
		step(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	}
	if data, err := os.ReadFile(path); err != nil || len(data) == 0 {
		t.Fatal("missing first export", err)
	}
}

func TestTabActivityConnectionAndSchema(t *testing.T) {
	m := NewWithDSN(&config.Config{}, db.DemoDSN)
	defer func() { m.Close() }()
	origin := m.workspace
	open := tabReplies(m.Init())[0]
	m.addWorkspace("other")
	checkActivity(t, &m, origin, "◌")
	if cmd := step(&m, open); cmd == nil || origin.running != schemaWork || origin.unread {
		t.Fatal("connection reported ready before schema fetch")
	}
	checkActivity(t, &m, origin, "◌")
	step(&m, tabMsg{origin, response{origin.session, schemasMsg{err: errors.New("unavailable")}}})
	checkActivity(t, &m, origin, "!")
	if origin.unread || origin.activityLabel() != "Schema failed" {
		t.Fatal("missing schema error")
	}
}

func TestTabActivityPickerFailureAndDismissal(t *testing.T) {
	m := activityApp(t)
	origin := m.workspace
	m.openCatalog("city")
	search := m.picker
	m.activate(1)
	step(m, tabMsg{origin, response{origin.session, pickerResult{target: search, failed: true, note: "unavailable"}}})
	checkActivity(t, m, origin, "!")
	m.activate(0)
	step(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	checkActivity(t, m, origin, "●")

	m.cfg.History = true
	m.openHistory()
	history := m.picker
	checkActivity(t, m, origin, "◌")
	step(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	m.activate(1)
	step(m, tabMsg{origin, response{origin.session, historyResult{picker: history, err: errors.New("late")}}})
	checkActivity(t, m, origin, "○")
	if origin.dialog != nil {
		t.Fatal("dismissed history search opened a notification")
	}
}

func TestTabActivityCancelledTable(t *testing.T) {
	m := activityApp(t)
	origin := m.workspace
	late := loadReplies(t, m, "customers", true)
	m.beginWork(sqlWork)
	m.cancelSelection()
	m.activate(1)
	for _, event := range late {
		step(m, event)
	}
	if origin.running != sqlWork || origin.failed != 0 || origin.unread {
		t.Fatalf("cancelled table affected concurrent SQL or left a marker: %+v", origin.tabActivity)
	}
}

func TestTabActivitySchemaFailureStopsTable(t *testing.T) {
	m := activityApp(t)
	late := loadReplies(t, m, "customers", true)
	m.beginWork(schemaWork)
	step(m, schemasMsg{err: errors.New("unavailable")})
	for _, event := range late {
		step(m, event)
	}
	if m.running != 0 || m.failed != schemaWork || m.selection != nil || m.tableview.DataActive() {
		t.Fatalf("failed schema left a stale page or busy marker: %+v", m.tabActivity)
	}
}
