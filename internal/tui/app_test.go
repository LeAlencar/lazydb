package tui

import (
	"context"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/sshtunnel"
	"github.com/lealencar/lazydb/internal/tui/components/connmanager"
	"github.com/lealencar/lazydb/internal/tui/components/queryeditor"
	"github.com/lealencar/lazydb/internal/tui/components/sidebar"
	"github.com/lealencar/lazydb/internal/tui/components/tableview"
)

func testApp(t *testing.T) Model {
	m := NewWithDSN(&config.Config{}, "unused")
	t.Cleanup(m.Close)
	m.sidebar.SetSchemas([]sidebar.SchemaEntry{{Name: "public", Tables: []db.TableInfo{{Name: "customers"}, {Name: "orders"}}}})
	step(&m, tea.WindowSizeMsg{Width: 80, Height: 24})
	return m
}

func step(m *Model, msg tea.Msg) tea.Cmd {
	updated, cmd := m.Update(msg)
	*m = updated.(Model)
	return cmd
}

func typeText(m *Model, s string) {
	for _, r := range s {
		step(m, tea.KeyPressMsg{Code: r, Text: string(r)})
	}
}

func TestAgentInboxFocusAndLayout(t *testing.T) {
	m, drive := plainApp(t, &config.Config{}, db.DemoDSN)
	key := bookmarkKeys(m, drive)
	key(":")
	m.production = true
	const draft = "SELECT '未保存 👩‍💻'"
	m.queryeditor.SetQuery(draft)
	key(tea.KeyPressMsg{Code: tea.KeyLeft, Mod: tea.ModShift})
	original, result := m.sqlBuffer, m.queryeditor.Results()
	key(controlKey('k'), "approvals")
	checkCues(t, m, panelQuery, "Agent Inbox", "Status only")
	if m.inbox.panel != nil || m.inbox.listener != nil {
		t.Fatal("palette preview opened the inbox")
	}
	load := step(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if load == nil || m.inbox.panel == nil {
		t.Fatal("missing asynchronous activity read")
	}
	late := load()
	step(m, late)
	checkCues(t, m, panelQuery, "Agent Inbox", "Status only", "No pending reviews", "l listen", "Esc back")
	key("var", tea.KeyEnter, tea.KeyF5, controlKey('b'), "c", tea.PasteMsg{Content: "hidden"})
	key("l", tea.PasteMsg{Content: "東京\x1b[2J"})
	if view := checkFrame(t, m, 32, 12); !strings.Contains(view, `\u6771\u4eac\x1b`) || strings.Contains(view, "未保存") {
		t.Fatal("unsafe input or leaked draft", view)
	}
	key(tea.KeyEnter, tea.KeyEscape, tea.KeyEscape)
	if m.inbox.listener != nil || m.inbox.panel != nil || len(m.tabs) != 1 || m.sqlBuffer != original || m.activePanel != panelQuery ||
		m.queryeditor.SQL() != draft || !m.queryeditor.HasSelection() || m.queryeditor.Results() != result || m.dialog != nil {
		t.Fatal("inbox changed the editor, tab or selection")
	}
	// A queued F5 can arrive after the panel opens. Neither review may
	// take the other one's confirmation keys.
	key(tea.KeyRight)
	submit := step(m, tea.KeyPressMsg{Code: tea.KeyF5})
	key(controlKey('k'), "inbox")
	step(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	drive(submit)
	key(controlKey('y'), "a", tea.KeyEnter)
	if step(m, late) != nil || !m.inbox.panel.loading || m.dialog == nil || m.dialog.mode != runDialog || m.dialog.sql != draft || m.cancelQuery != nil {
		t.Fatal("stale reply or inbox input interfered with production review")
	}
	key(tea.KeyEscape)
	if m.inbox.panel != nil || m.dialog == nil || !strings.Contains(checkFrame(t, m, 80, 24), "PROD") {
		t.Fatal("did not restore production confirmation")
	}
}

func TestGlobalSearchFocusAndLayout(t *testing.T) {
	m, drive := plainApp(t, &config.Config{Snippets: map[string]string{"Café 東京": "SELECT 'hidden'"}}, db.DemoDSN)
	key := bookmarkKeys(m, drive)
	key(":")
	m.queryeditor.SetQuery("SELECT 'unsaved'")
	draft := m.queryeditor.SQL()
	key(controlKey('k'), "global", tea.KeyEnter, tea.PasteMsg{Content: "QUERY:cafe\u0301 東京👩‍💻"}, tea.KeyBackspace)
	checkCues(t, m, panelQuery, "Global search", "> [query] Café 東京", "Snippets", "enter insert", "esc close")
	frame := checkFrame(t, m, 144, 44)
	for _, private := range []string{"hidden", "unsaved", "São Paulo", "Marina"} {
		if strings.Contains(frame, private) {
			t.Fatal("search exposed SQL or data", frame)
		}
	}
	key(tea.KeyTab)
	checkCues(t, m, panelQuery, "No matches", "buffer:")
	key(tea.KeyEnter, tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift})
	checkCues(t, m, panelQuery, "> [query] Café 東京")
	key(tea.KeyEscape)
	if m.picker != nil || m.activePanel != panelQuery || m.queryeditor.SQL() != draft || m.running != 0 {
		t.Fatal("cancel changed the editor or left a search running")
	}
	key(tea.KeyF1)
	if !strings.Contains(ansi.Strip(strings.Join(m.helpLines(), "\n")), "global search") {
		t.Fatal("global search missing from help")
	}
}

func TestClientManagerEmptyAndCancel(t *testing.T) {
	m, _ := plainApp(t, &config.Config{ActiveConnIndex: -1}, db.DemoDSN)
	typeText(m, ":")
	m.queryeditor.SetQuery("SELECT 'private draft'")
	step(m, controlKey('b'))
	typeText(m, "s")
	checkCues(t, m, panelQuery, "No clients yet", "Manage clients")
	original, picker := m.workspace, m.picker
	step(m, controlKey('e'))
	clientChoice(t, m, "create")
	checkCues(t, m, panelQuery, "Add a saved profile first", "esc back")
	step(m, tea.KeyPressMsg{Code: tea.KeyBackspace})
	checkCues(t, m, panelQuery, "> Create client", "create_", "esc close")
	step(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.clients != nil || m.picker != picker || m.workspace != original {
		t.Fatal("cancel did not restore the client browser")
	}
	step(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.picker != nil || m.activePanel != panelQuery || m.queryeditor.SQL() != "SELECT 'private draft'" {
		t.Fatal("management changed the editor focus or draft")
	}
}

func TestEditorOwnsPrintableKeys(t *testing.T) {
	m := testApp(t)
	typeText(&m, ":")
	sql := "select 'q?t:c'::text"
	typeText(&m, sql)
	cmd := step(&m, tea.KeyPressMsg{Code: tea.KeyF5})
	if cmd == nil {
		t.Fatal("F5 did not execute query")
	}
	exec, ok := cmd().(tabMsg).msg.(queryeditor.ExecuteQueryMsg)
	if !ok || exec.Query != sql || m.showHelp || m.connmanager.Active() {
		t.Fatalf("wrong query or focus: %#v", exec)
	}
	step(&m, exec)
	m.snapLayout()
	if !strings.Contains(ansi.Strip(m.View().Content), "Not connected") {
		t.Fatal("missing connection error")
	}
	if step(&m, tea.KeyPressMsg{Code: tea.KeyF5}) == nil {
		t.Fatal("editor stuck loading after error")
	}
}

func TestQuickLookResultFocusAndLayout(t *testing.T) {
	m, drive := plainApp(t, &config.Config{VimNavigation: true}, db.DemoDSN)
	key := bookmarkKeys(m, drive)
	key(":", controlKey('r'), "select 'a b'")
	draft := m.queryeditor.SQL()
	if draft != "select 'a b'" || m.looking() {
		t.Fatal("space left the editor", draft)
	}
	const text = "東京 Cafe\u0301 👩‍💻"
	data := &db.QueryResult{
		Columns: []string{"dup", "private", "dup", "empty", "null", "raw", "last"},
		Rows: [][]string{{"other", "hidden", "other", "", "", "", ""},
			{"NULL", "hidden", text, "", "ignored", "one\ntwo\x1b", strings.Repeat("京都", 50)}},
		Nulls: [][]bool{nil, {false, false, false, false, true}}, Truncated: true,
	}
	m.queryeditor.AddBatch("unrelated SQL", render.NewGrid(data), false)
	key(controlKey('o'), tea.KeyDown, tea.KeyRight, tea.KeyF7, tea.KeySpace, tea.KeyDown, controlKey(tea.KeyLeft), tea.KeyEnter)
	key("/a b")
	if m.looking() || m.motion.text != "a b" {
		t.Fatal("space left Vim search")
	}
	key(tea.KeyEscape)
	before := ansi.Strip(m.View().Content)
	key(tea.KeySpace, tea.KeyF5, tea.KeyTab, tea.PasteMsg{Content: "change"})
	checkCues(t, m, panelQuery, "Quick Look", "Row 2/2", "Truncated", "1 hidden", "> #3 dup", text, "esc back")
	frame := checkFrame(t, m, 144, 44)
	for _, want := range []string{"'NULL'", "''", "one↵two␛", "#5 null"} {
		if !strings.Contains(frame, want) {
			t.Fatal(frame)
		}
	}
	for _, skip := range []string{"private", "other", "ignored", "unrelated SQL", draft} {
		if strings.Contains(frame, skip) {
			t.Fatal("unexpected data in preview", frame)
		}
	}
	key(tea.KeyEnd)
	checkCues(t, m, panelQuery, "> #7 last", "京都", "…")
	checkFrame(t, m, 80, 24)
	key(tea.KeyEscape)
	if got, row, col := m.queryeditor.SelectedCell(); got != data || row != 1 || col != 2 ||
		m.activePanel != panelQuery || !m.queryeditor.Browsing() || m.queryeditor.SQL() != draft || before != ansi.Strip(m.View().Content) {
		t.Fatal("Quick Look changed the original grid or draft")
	}
	key(tea.KeyEnter, "/a b")
	if !m.columnGrid().FindingField() || m.looking() {
		t.Fatal("record navigation or field search lost focus")
	}
}

func TestReportTemplateEditorFocusAndLayout(t *testing.T) {
	m, drive, _ := reportApp(t, "SELECT '東京', {{n:int}}")
	key := bookmarkKeys(m, drive)
	key(":")
	const sql = "SELECT 'private draft'"
	m.queryeditor.SetQuery(sql)
	results := m.queryeditor.Results()
	chooseTemplateEdit(t, m, drive, "orders")
	key(", 'Cafe\u0301'")
	for _, w := range []int{32, 43, 68, 120} {
		view := checkFrame(t, m, w, 12)
		if !strings.Contains(view, "review") || !strings.Contains(view, "東京") || strings.Contains(view, "private draft") {
			t.Fatal(view)
		}
	}
	key(controlKey('p'))
	for _, w := range []int{32, 43, 68, 120} {
		view := checkFrame(t, m, w, 12)
		if !strings.Contains(view, "^Y replace") || strings.Contains(view, "private draft") {
			t.Fatal(view)
		}
	}
	key(tea.KeyEnd)
	if m.dialog.offset == 0 || !strings.Contains(ansi.Strip(m.View().Content), "東京") {
		t.Fatal("cannot scroll to SQL")
	}
	key(tea.WindowSizeMsg{Width: 31, Height: 11}, controlKey('y'))
	if m.dialog == nil || m.dialog.mode != templateReviewDialog {
		t.Fatal("invisible confirmation accepted")
	}
	key(tea.WindowSizeMsg{Width: 80, Height: 24}, tea.KeyEscape, "!")
	if m.dialog != nil || m.activePanel != panelQuery || m.queryeditor.SQL() != sql+"!" || m.queryeditor.Results() != results {
		t.Fatal("cancel lost focus, draft or results")
	}
}

func TestDraftEditorFocusAndGuard(t *testing.T) {
	cfg, _ := sessionFixture(t)
	cfg.History, cfg.Home = true, true
	cfg.Appearance.ReducedMotion = true
	cfg.Connections[0].Production = true
	const selection = "SELECT '東京'"
	const proposal = "-- --demo\nDELETE FROM Inventory;\n" + selection
	path := filepath.Join(t.TempDir(), "proposal.sql")
	writeFixtureSQL(t, path, "\ufeff"+strings.ReplaceAll(proposal, "\n", "\r\n"))
	m, err := NewWithDraft(cfg, "", path, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	step(&m, m.connectCmd()())
	if m.pool == nil || m.sessionPath != "" || m.home != nil || m.dialog != nil || m.demoStartup ||
		!m.production || m.profileName != "warehouse" || m.path != "" || !m.dirty() || m.queryeditor.SQL() != proposal {
		t.Fatal("expected a fresh, unbound draft with the selected profile and production guard")
	}
	if cmd := step(&m, schemasMsg{}); cmd != nil || m.queryeditor.Running() || m.queryeditor.Results() != nil {
		t.Fatal("catalog completion submitted a draft")
	}
	for _, size := range [][2]int{{32, 12}, {68, 21}, {80, 24}, {144, 44}} {
		frame := checkFrame(t, &m, size[0], size[1])
		if m.activePanel != panelQuery || m.animating || !utf8.ValidString(frame) ||
			!strings.Contains(frame, "PROD") || !strings.Contains(frame, "warehouse") || !strings.Contains(frame, "*Draft 1") {
			t.Fatal(frame)
		}
	}
	typeText(&m, "!")
	step(&m, controlKey('p'))
	if m.queryeditor.SQL() != proposal+"!" {
		t.Fatal("draft was recorded in editor history")
	}
	step(&m, tea.KeyPressMsg{Code: tea.KeyBackspace})
	for range []rune(selection) {
		step(&m, tea.KeyPressMsg{Code: tea.KeyLeft, Mod: tea.ModShift})
	}
	original := m.sqlBuffer
	step(&m, controlKey('b'))
	typeText(&m, "aSELECT 2")
	if original == m.sqlBuffer || m.queryeditor.SQL() != "SELECT 2" {
		t.Fatal("draft leaked into a second buffer")
	}
	step(&m, controlKey('b'))
	typeText(&m, "[")
	for _, test := range []struct {
		key rune
		sql string
	}{{tea.KeyF6, selection}, {tea.KeyF5, proposal}} {
		submit := step(&m, tea.KeyPressMsg{Code: test.key})
		if submit == nil {
			t.Fatal("missing run request")
		}
		step(&m, submit())
		if m.dialog == nil || m.dialog.mode != runDialog || m.dialog.sql != test.sql || m.cancelQuery != nil {
			t.Fatal("wrong SQL or missing production review")
		}
		if test.key == tea.KeyF6 {
			step(&m, tea.KeyPressMsg{Code: tea.KeyEscape})
			if entries, err := m.queries.Recent(t.Context()); err != nil || len(entries) != 0 {
				t.Fatal("loading or cancelling a draft added to SQL history", err)
			}
			continue
		}
		step(&m, controlKey('y')) // Cancel before dispatching the database command.
		if m.cancelQuery == nil {
			t.Fatal("approval did not start a cancellable run")
		}
		step(&m, controlKey('x'))
	}
	if m.sqlBuffer != original || m.cancelQuery != nil || m.queryeditor.Running() || m.queryeditor.SQL() != proposal ||
		!strings.Contains(checkFrame(t, &m, 80, 24), "F6 selection") {
		t.Fatal("cancellation changed the draft or selection")
	}
	step(&m, controlKey('s'))
	if m.dialog == nil || m.dialog.mode != sqlPathDialog {
		t.Fatal("saving a proposal should prompt for a destination")
	}
	checkFixtureSQL(t, path, "\ufeff"+strings.ReplaceAll(proposal, "\n", "\r\n"))
}

func TestDeliveryHistoryCenterFocus(t *testing.T) {
	m, drive, _ := reportApp(t, "SELECT 1 AS id")
	m.KeepReceipts(5)
	key := bookmarkKeys(m, drive)
	key(":")
	m.queryeditor.SetQuery("SELECT 'private_draft'")
	pickReport(t, m, drive)
	reviewReport(t, m, "id", filepath.Join(t.TempDir(), "private_東京.csv"))
	key(controlKey('y'), "e", controlKey('y'), tea.KeyEscape)
	key(controlKey('k'), "report center", tea.KeyEnter, tea.KeyTab, "tui csv unchecked")
	for _, size := range [][2]int{{32, 12}, {80, 24}, {112, 32}} {
		frame := checkFrame(t, m, size[0], size[1])
		if !strings.Contains(frame, "1 row") || !strings.Contains(frame, "[0]") || strings.Contains(frame, "private_") || strings.Contains(frame, "^P paths") ||
			size[0] > 32 && !strings.Contains(frame, "TUI · query_result · unchecked") {
			t.Fatal(frame)
		}
	}
	key(controlKey('p'))
	if m.dialog != nil {
		t.Fatal("path action on a summary")
	}
	key(tea.KeyEnter)
	if m.dialog == nil || m.dialog.mode != reportCenterDialog {
		t.Fatal("summary opened an execution flow")
	}
	key(tea.KeyEscape, controlKey('u'), tea.PasteMsg{Content: "Café 東京"}, tea.KeyEscape)
	if m.activePanel != panelQuery || m.queryeditor.SQL() != "SELECT 'private_draft'" || m.hasRunningSQL() {
		t.Fatal("review changed focus or ran a query")
	}
}

func TestSavedReportEditorFocus(t *testing.T) {
	m, dispatch, _ := reportApp(t, "SELECT {{label:text}} AS label")
	typeText(m, ":")
	const draft = "SELECT 'unsaved draft'"
	m.queryeditor.SetQuery(draft)
	pickReport(t, m, dispatch)
	reviewReport(t, m, strings.Repeat("東京", 50), "label")
	for _, width := range []int{32, 43, 68, 120} {
		view := checkFrame(t, m, width, 12)
		if !strings.Contains(view, "^Y") || strings.Contains(view, "unsaved draft") {
			t.Fatal(view)
		}
	}
	step(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	typeText(m, "!")
	if m.activePanel != panelQuery || m.queryeditor.SQL() != draft+"!" || m.dialog != nil {
		t.Fatal("cancelling review lost editor focus or changed the draft")
	}
}

func TestExternalEditorFocus(t *testing.T) {
	m, dispatch := demoApp(t)
	m.production = true
	m.relatedPreview = false
	data := m.queryeditor.Results()
	t.Setenv("VISUAL", fakeEditorCommand(t, "save"))
	t.Setenv("EDITOR", "missing-fallback-editor")
	step(m, controlKey('g'))
	if m.editor != nil || m.activePanel != panelMain {
		t.Fatal("Ctrl+G stole focus outside the SQL editor")
	}
	m.queryeditor.SetQuery(editorDraft)
	step(m, controlKey('k'))
	typeText(m, "external editor")
	view := checkFrame(t, m, 80, 24)
	if !strings.Contains(view, "Edit SQL in external editor") || !strings.Contains(view, "ctrl+g") {
		t.Fatal("missing editor command or shortcut", view)
	}
	if cmd := step(m, tea.KeyPressMsg{Code: tea.KeyEnter}); cmd == nil || m.editor == nil || m.picker != nil {
		t.Fatal("palette did not start the editor")
	}
	e := m.editor
	if cmd := step(m, editorDone{e, e.Run()}); cmd != nil || m.dialog != nil || m.editor != nil {
		t.Fatal("edit failed or returned an unexpected command")
	}
	for _, width := range []int{32, 67, 80, 120} {
		checkFrame(t, m, width, 12)
	}
	if !m.showQuery || m.activePanel != panelQuery || m.queryeditor.SQL() != editedDraft ||
		m.queryeditor.Results() != data || m.cancelQuery != nil {
		t.Fatal("edit lost focus, changed the results or ran SQL")
	}
	typeText(m, "!")
	if m.queryeditor.SQL() != editedDraft+"!" {
		t.Fatal("SQL editor did not regain keyboard focus")
	}
	dispatch(step(m, tea.KeyPressMsg{Code: tea.KeyF5}))
	if m.dialog == nil || m.dialog.mode != runDialog || m.dialog.sql != strings.TrimSpace(editedDraft+"!") {
		t.Fatal("explicit F5 skipped production confirmation")
	}
}

func TestSQLSelectionFocusAndDiscovery(t *testing.T) {
	m, drive := plainApp(t, &config.Config{}, db.DemoDSN)
	m.production = true
	key := bookmarkKeys(m, drive)
	up := tea.KeyPressMsg{Code: tea.KeyUp, Mod: tea.ModAlt}
	down := tea.KeyPressMsg{Code: tea.KeyDown, Mod: tea.ModAlt}
	const statement = "select  1,2 from customers"
	const draft = "SELECT '東京;';\n" + statement
	m.queryeditor.SetQuery(draft)
	data := m.queryeditor.Results()
	key(up, down)
	if m.activePanel != panelMain {
		t.Fatal("selection keys took focus outside the editor")
	}
	key(":", tea.KeyF1)
	help := ansi.Strip(strings.Join(m.helpLines(), "\n"))
	for _, hint := range []string{"alt+up", "expand selection", "alt+down", "shrink selection"} {
		if !strings.Contains(help, hint) {
			t.Fatalf("missing selection shortcut %q", hint)
		}
	}
	key(tea.KeyEscape)
	choose := func(title, shortcut, effect string) {
		t.Helper()
		key(controlKey('k'), title)
		if entries := m.matches(); len(entries) == 0 || entries[0].title != title || entries[0].detail != shortcut {
			t.Fatalf("missing palette command %q", title)
		}
		checkCues(t, m, panelQuery, "Preview", effect)
		if step(m, tea.KeyPressMsg{Code: tea.KeyEnter}) != nil || m.picker != nil || m.dialog != nil || m.hasRunningSQL() {
			t.Fatal("selecting SQL scheduled work or opened a dialog")
		}
	}
	choose("Expand SQL selection", "alt+up", "Select enclosing SQL")
	checkCues(t, m, panelQuery, "F6 selection")
	key(up, up, down)
	choose("Shrink SQL selection", "alt+down", "Restore prior selection")
	key(up, up, tea.KeyF10)
	if m.dialog == nil || m.dialog.mode != formatDialog || m.queryeditor.SQL() != draft {
		t.Fatal("expanded statement did not reach format review")
	}
	key(tea.KeyEscape, down, tea.KeyF6)
	if m.dialog == nil || m.dialog.mode != runDialog || m.dialog.sql != "from customers" {
		t.Fatal("F6 lost the shrunk selection or skipped production review")
	}
	key(tea.KeyEscape, controlKey('o'), up, down)
	if !m.queryeditor.Browsing() || m.queryeditor.Results() != data || m.queryeditor.SQL() != draft || m.hasRunningSQL() {
		t.Fatal("selection keys disturbed results, draft or focus")
	}
}

func TestSQLCursorFocusAndWidths(t *testing.T) {
	m, drive := plainApp(t, &config.Config{}, db.DemoDSN)
	key := bookmarkKeys(m, drive)
	const draft = "SELECT city, city FROM customers ORDER BY city"
	m.queryeditor.SetQuery(draft)
	m.production = true
	key(":", controlKey('k'), "select next occurrence", tea.KeyEnter)
	checkCues(t, m, panelQuery, "2 cursors", "esc one cursor")
	key(tea.KeyPressMsg{Code: 'n', Mod: tea.ModAlt})
	checkCues(t, m, panelQuery, "3 cursors")
	previous := m.queryeditor.Results()
	for _, k := range []tea.KeyPressMsg{
		{Code: tea.KeyF2}, controlKey(' '), {Code: tea.KeyF5}, controlKey(tea.KeyEnter),
		{Code: tea.KeyF6}, {Code: tea.KeyF10}, controlKey('g'),
	} {
		if step(m, k) != nil || m.dialog != nil || m.editor != nil || m.queryeditor.Completing() ||
			m.queryeditor.Running() || !m.queryeditor.MultiCursor() || m.queryeditor.SQL() != draft {
			t.Fatalf("%s escaped simultaneous editing", k.String())
		}
	}
	key(controlKey('k'))
	for _, e := range m.matches() {
		switch e.action {
		case "statement", "complete", "external-editor", "format":
			t.Fatalf("unsafe palette action %q", e.action)
		}
	}
	key(tea.KeyEscape, tea.PasteMsg{Content: "東京"}, tea.KeyEscape)
	if m.queryeditor.MultiCursor() || m.queryeditor.SQL() != strings.ReplaceAll(draft, "city", "東京") || m.queryeditor.Results() != previous {
		t.Fatal("paste or Esc changed results or edited the wrong matches")
	}
	checkCues(t, m, panelQuery, "undo multiple edits")
	key(controlKey('z'), tea.KeyF5)
	if m.dialog == nil || m.dialog.mode != runDialog || m.dialog.sql != draft {
		t.Fatal("undo or production confirmation lost the original SQL")
	}
	key(tea.KeyEscape, tea.KeyEscape)
	if m.activePanel == panelQuery || m.showQuery {
		t.Fatal("ordinary Esc did not close the editor")
	}
}

func TestFormatSQLPreviewFocus(t *testing.T) {
	m, _ := demoApp(t)
	m.production = true
	m.relatedPreview = false
	const draft = "select  [city],count(*) from customers where name <> '東京,  João' group by city order by city;"
	const formatted = "select [city], count(*)\nfrom customers\nwhere name <> '東京,  João'\ngroup by city\norder by city;"
	m.queryeditor.SetQuery(draft)
	data := m.queryeditor.Results()
	press := func(k tea.KeyPressMsg) {
		t.Helper()
		if cmd := step(m, k); cmd != nil {
			t.Fatalf("unexpected command for %s", k.String())
		}
	}
	f10 := tea.KeyPressMsg{Code: tea.KeyF10}
	press(f10)
	if m.dialog != nil || m.activePanel != panelMain {
		t.Fatal("F10 took focus outside the editor")
	}
	typeText(m, ":")
	press(f10)
	if m.dialog == nil || m.dialog.mode != formatDialog || m.dialog.edit.SQL() != formatted || m.queryeditor.SQL() != draft {
		t.Fatal("expected a SQLite preview without replacing the draft")
	}
	for _, width := range []int{32, 43, 68, 120} {
		view := checkFrame(t, m, width, 12)
		for _, hint := range []string{"Format SQL", "enter apply", "esc"} {
			if !strings.Contains(view, hint) {
				t.Fatalf("missing %q at width %d\n%s", hint, width, view)
			}
		}
	}
	press(tea.KeyPressMsg{Code: tea.KeyEnd})
	if m.dialog.offset == 0 {
		t.Fatal("cannot scroll formatted SQL")
	}
	press(tea.KeyPressMsg{Code: tea.KeyF5})
	press(tea.KeyPressMsg{Code: tea.KeyF6})
	press(controlKey(tea.KeyEnter))
	press(controlKey('y'))
	step(m, tea.PasteMsg{Content: "changed"})
	press(tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.dialog != nil || m.activePanel != panelQuery || m.queryeditor.SQL() != draft || m.queryeditor.CanUndoFormat() {
		t.Fatal("cancel or execution keys changed the original draft or focus")
	}
	press(f10)
	press(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.dialog != nil || m.activePanel != panelQuery || m.queryeditor.SQL() != formatted || !strings.Contains(checkFrame(t, m, 80, 24), "undo format") {
		t.Fatal("apply lost editor focus, undo hint or exact SQL")
	}
	press(controlKey('z'))
	if m.activePanel != panelQuery || m.queryeditor.SQL() != draft || m.queryeditor.Results() != data || m.cancelQuery != nil {
		t.Fatal("undo changed the SQL, results or execution state")
	}
	press(controlKey('o'))
	press(f10)
	if !m.queryeditor.Browsing() || m.dialog != nil {
		t.Fatal("format took focus while browsing results")
	}
}

func TestFormatSQLPaletteAndRefusal(t *testing.T) {
	m, _ := demoApp(t)
	m.queryeditor.SetQuery("select 1,2 from customers")
	step(m, controlKey('k'))
	typeText(m, "format sql")
	step(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.picker != nil || m.dialog == nil || m.dialog.mode != formatDialog || m.activePanel != panelQuery {
		t.Fatal("palette did not focus the SQL preview")
	}
	step(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.queryeditor.SQL() != "select 1, 2\nfrom customers" || m.cancelQuery != nil {
		t.Fatal("unexpected result of applying the preview")
	}
	m.queryeditor.SetQuery("SELECT 'unfinished")
	step(m, tea.KeyPressMsg{Code: tea.KeyF10})
	if m.dialog == nil || m.dialog.mode != messageDialog || !strings.Contains(checkFrame(t, m, 80, 24), "Close quoted text") {
		t.Fatal("missing formatting refusal")
	}
	step(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	typeText(m, "'")
	if m.activePanel != panelQuery || m.queryeditor.SQL() != "SELECT 'unfinished'" || m.queryeditor.CanUndoFormat() {
		t.Fatal("format refusal lost focus, changed text or kept a stale undo")
	}
}

func TestFormatReviewStatementOnly(t *testing.T) {
	m, _ := plainApp(t, &config.Config{}, db.DemoDSN)
	typeText(m, ":")
	const prefix = "SELECT  'outside;';\n"
	const selected = "select  '東京',x from t;"
	const formatted = "select '東京', x\nfrom t;"
	m.queryeditor.SetQuery(prefix + selected)
	for range selected {
		step(m, tea.KeyPressMsg{Code: tea.KeyLeft, Mod: tea.ModShift})
	}
	press := func(key rune) {
		t.Helper()
		if step(m, tea.KeyPressMsg{Code: key}) != nil {
			t.Fatal("unexpected command in format review")
		}
	}
	press(tea.KeyF10)
	checkCues(t, m, panelQuery, "Before", "enter apply", "esc cancel")
	if m.dialog == nil || strings.Join(m.dialog.lines, "\n") != "Before\n"+selected+"\n\nAfter\n"+formatted {
		t.Fatal("review did not isolate the selected statement")
	}
	press(tea.KeyEnd)
	if view := checkFrame(t, m, 32, 12); !strings.Contains(view, "After") || !strings.Contains(view, "from t;") {
		t.Fatal(view)
	}
	press(tea.KeyEscape)
	checkCues(t, m, panelQuery, "F6 selection")
	press(tea.KeyF10)
	press(tea.KeyEnter)
	if m.queryeditor.SQL() != prefix+formatted || m.queryeditor.Running() || m.cancelQuery != nil {
		t.Fatal("review changed another statement or started a query")
	}
	checkCues(t, m, panelQuery, "F6 selection")
	step(m, controlKey('z'))
	if m.queryeditor.SQL() != prefix+selected || m.queryeditor.CanUndoFormat() {
		t.Fatal("undo changed draft or left a stale edit")
	}
	checkCues(t, m, panelQuery, "F6 selection")
}

func TestFilterAndHelpOwnInput(t *testing.T) {
	m := testApp(t)
	typeText(&m, "/cust")
	if !m.sidebar.Filtering() || m.connmanager.Active() {
		t.Fatal("shortcut stole filter focus")
	}
	cmd := step(&m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil || cmd().(tabMsg).msg.(sidebar.TableSelectedMsg).Table != "customers" {
		t.Fatal("wrong filtered table")
	}
	typeText(&m, "?c")
	screen := ansi.Strip(m.View().Content)
	for _, want := range []string{"Keyboard shortcuts", "ctrl+enter", "filter", "columns", "copy", "saved reports", "edit theme"} {
		if !strings.Contains(screen, want) {
			t.Errorf("help missing %s", want)
		}
	}
	if m.connmanager.Active() {
		t.Fatal("help forwarded a shortcut")
	}
}

func TestFavoriteViewKeyboardFocusAndWidths(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"HOME", "USERPROFILE", "XDG_CONFIG_HOME", "APPDATA"} {
		t.Setenv(name, dir)
	}
	m, dispatch := demoApp(t)
	esc := tea.KeyPressMsg{Code: tea.KeyEscape}
	enter := tea.KeyPressMsg{Code: tea.KeyEnter}
	step(m, esc)
	step(m, tea.KeyPressMsg{Code: tea.KeyDown})
	dispatch(step(m, controlKey('s')))
	if m.activePanel != panelSidebar || m.currentTable().Table != "orders" {
		t.Fatal("starring the Explorer selection opened it")
	}
	typeText(m, ":")
	m.queryeditor.SetQuery("draft")
	step(m, controlKey('k'))
	typeText(m, "search favorites")
	dispatch(step(m, enter))
	typeText(m, "pnd")
	if rows := m.matches(); len(rows) != 1 || rows[0].detail != "view" || rows[0].table.Table != "pending_orders" {
		t.Fatal("wrong favorite", rows)
	}
	for _, width := range []int{32, 48, 68, 120} {
		screen := checkFrame(t, m, width, 12)
		if !strings.Contains(screen, "Favorites") || !strings.Contains(screen, "ctrl+s remove") {
			t.Fatalf("missing favorites controls at %d columns\n%s", width, screen)
		}
	}
	late := step(m, enter)
	step(m, esc)
	dispatch(late)
	if m.picker != nil || m.activePanel != panelQuery || m.queryeditor.SQL() != "draft" || m.currentTable().Table != "orders" {
		t.Fatal("cancelled check moved focus or changed draft")
	}
	showFavorites(m, dispatch, "pnd")
	dispatch(step(m, enter))
	if m.activePanel != panelMain || !m.tableview.DataActive() || m.currentTable().Table != "pending_orders" {
		t.Fatal("favorite did not open the view")
	}
}

func TestVimPromptLayoutAndFocus(t *testing.T) {
	m, _ := configuredApp(t, &config.Config{VimNavigation: true}, db.DemoDSN)
	m.relatedPreview = false
	esc := tea.KeyPressMsg{Code: tea.KeyEscape}
	typeText(m, "24")
	if view := checkFrame(t, m, 32, 12); !strings.Contains(view, "Vim 24") || !strings.Contains(view, "esc cancel") {
		t.Fatal(view)
	}
	step(m, esc)
	typeText(m, "2/")
	step(m, tea.PasteMsg{Content: strings.Repeat("東京", 18) + "\x1b[2Jé👩‍💻"})
	step(m, tea.KeyPressMsg{Code: tea.KeyBackspace})
	for _, width := range []int{32, 47, 48, 68, 120} {
		view := checkFrame(t, m, width, 12)
		if !strings.Contains(view, "2/") || !strings.Contains(view, "é") || !strings.Contains(view, "esc cancel") || strings.Contains(view, "👩") {
			t.Fatalf("prompt lost its direction, tail or cancel hint at %d\n%s", width, view)
		}
	}
	step(m, esc)
	if m.activePanel != panelMain || m.tableview.Bookmark().Row != 0 || m.motionHelp() != "" {
		t.Fatal("Escape did more than cancel search")
	}
	typeText(m, "3")
	step(m, tea.KeyPressMsg{Code: tea.KeyTab})
	m.queryeditor.SetQuery("")
	const text = "3j0$/?nN"
	typeText(m, text)
	if m.activePanel != panelQuery || m.queryeditor.SQL() != text || m.motionHelp() != "" {
		t.Fatal("grid commands consumed SQL or survived a focus change")
	}
	step(m, controlKey('o'))
	typeText(m, "?SÃO")
	step(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if value, _ := m.columnGrid().Selected(); value != "São Paulo" || m.queryeditor.SQL() != text {
		t.Fatalf("selected %q or modified the draft", value)
	}
	typeText(m, "2/")
	step(m, esc)
	if !m.queryeditor.Browsing() || m.motionHelp() != "" {
		t.Fatal("cancelling search left results or retained a prefix")
	}
	step(m, esc)
	if m.queryeditor.Browsing() || m.motion.source != nil {
		t.Fatal("returning to SQL retained grid state")
	}
}

func TestStaleResponseIgnored(t *testing.T) {
	m := testApp(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	m.tableview.SetLoading("public", "current")
	step(&m, response{ctx, tableMsg{result: &db.QueryResult{Columns: []string{"obsolete"}}}})
	if strings.Contains(ansi.Strip(m.View().Content), "obsolete") {
		t.Fatal("cancelled request reached screen")
	}
	step(&m, response{ctx, schemasMsg{}})
	typeText(&m, "j")
	if item, ok := m.sidebar.SelectedTable(); !ok || item.Table != "customers" {
		t.Fatal("stale catalog replaced current one")
	}
}

func TestRefreshCatalogPaletteFocus(t *testing.T) {
	m, dispatch := demoApp(t)
	m.relatedPreview = false
	typeText(m, ":")
	m.queryeditor.SetQuery("SELECT * FROM orders WHERE st")
	for _, width := range []int{32, 68, 120} {
		before := m.catalog
		step(m, controlKey('k'))
		typeText(m, "refresh catalog")
		if view := checkFrame(t, m, width, 20); !strings.Contains(view, "Refresh catalog") {
			t.Fatalf("missing action at width %d:\n%s", width, view)
		}
		dispatch(step(m, tea.KeyPressMsg{Code: tea.KeyEnter}))
		if m.catalog == before || m.picker != nil || m.activePanel != panelQuery || m.queryeditor.SQL() != "SELECT * FROM orders WHERE st" {
			t.Fatal("refresh lost the editor focus or draft")
		}
	}
}

func TestLayoutFitsWindow(t *testing.T) {
	m := testApp(t)
	m.tableview.SetLoading("public", "customers")
	m.tableview.SetData(&db.QueryResult{Columns: []string{"name", "amount", "name"}, Rows: [][]string{{"東京", "500", strings.Repeat("界", 100)}}})
	typeText(&m, ":SELECT 'São Paulo', count(*) FROM customers")
	for _, size := range [][2]int{{32, 12}, {48, 18}, {67, 21}, {68, 22}, {80, 24}, {120, 40}} {
		w, h := size[0], size[1]
		for _, state := range []string{"split", "full", "help", "table", "explorer", "connections"} {
			m.showQuery = state == "split" || state == "full"
			m.fullQuery = state == "full"
			m.showHelp = state == "help"
			m.connmanager.SetActive(state == "connections")
			switch {
			case m.showQuery:
				m.focus(panelQuery)
			case state == "table":
				m.focus(panelMain)
			default:
				m.focus(panelSidebar)
			}
			step(&m, tea.WindowSizeMsg{Width: w, Height: h})
			screen := m.View().Content
			lines := strings.Split(screen, "\n")
			if len(lines) != h {
				t.Errorf("%s %dx%d has %d lines", state, w, h, len(lines))
			}
			for _, line := range lines {
				if ansi.StringWidth(line) > w {
					t.Errorf("%s %dx%d overflow %q", state, w, h, ansi.Strip(line))
				}
			}
		}
	}
}

func TestSparklineLayoutAndFocus(t *testing.T) {
	m, _ := demoApp(t)
	m.relatedPreview = false
	typeText(m, "llj") // total on the second order
	g := m.columnGrid()
	row, col := g.Cursor()
	before := m.View().Content
	if g.Sparkline != nil || strings.Contains(ansi.Strip(before), " by id asc") {
		t.Fatal("chart enabled by default")
	}
	sparklineCommand(t, m)
	step(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.View().Content != before {
		t.Fatal("cancelling the order picker changed the grid")
	}
	sparklineCommand(t, m)
	typeText(m, "id")
	step(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	for _, size := range [][2]int{{80, 24}, {32, 12}, {67, 21}, {68, 22}, {120, 40}} {
		view := checkFrame(t, m, size[0], size[1])
		r, c := g.Cursor()
		if m.picker != nil || m.activePanel != panelMain || r != row || c != col || !strings.Contains(view, "154.25") {
			t.Fatalf("lost focus or selected value at %v\n%s", size, view)
		}
		if size[0] == 80 && (!strings.Contains(view, "total by id asc  p1 rows 1-5") || !strings.Contains(view, "[█]")) {
			t.Fatal(view)
		}
		if !m.reducedMotion || m.animating || m.View().Content != m.View().Content {
			t.Fatal("sparkline should stay still")
		}
	}
	checkFrame(t, m, 80, 24)
	sparklineCommand(t, m)
	if m.View().Content != before {
		t.Fatal("hiding the chart did not restore the original layout")
	}
}

func TestWatchReviewLayoutAndKeyFocus(t *testing.T) {
	data := &db.QueryResult{
		Columns: []string{"tenant", "id", "city"},
		Rows:    [][]string{{"x", "", "Porto"}, {"x", "", "東京"}},
		Nulls:   [][]bool{{false, true, false}, {false, false, false}},
	}
	m := NewWatch(t.Context(), strings.Repeat("-- review\n", 14)+"SELECT '東京' AS city", []string{"tenant", "id"}, time.Second, time.Minute,
		func(context.Context) (*db.QueryResult, error) { return data, nil })
	resize := func(w, h int) string {
		t.Helper()
		m.Update(tea.WindowSizeMsg{Width: w, Height: h})
		v := m.View()
		lines := strings.Split(v.Content, "\n")
		if !v.AltScreen || len(lines) > h {
			t.Fatalf("bad watch frame: %q", v.Content)
		}
		for _, l := range lines {
			if ansi.StringWidth(l) > w {
				t.Fatalf("overflow at %dx%d: %q", w, h, l)
			}
		}
		return ansi.Strip(v.Content)
	}
	if m.Init() != nil || !strings.Contains(resize(24, 6), "Review") || watchPress(m, 'p') != nil {
		t.Fatal("review must precede refresh")
	}
	watchPress(m, tea.KeyEnd)
	if !strings.Contains(resize(50, 10), "東京") {
		t.Fatal("could not scroll through the whole query")
	}
	resize(10, 2)
	if watchPress(m, tea.KeyEnter) != nil {
		t.Fatal("started without a visible review")
	}
	resize(80, 14)
	m.Update(watchPress(m, tea.KeyEnter)())
	watchPress(m, tea.KeyDown)
	watchPress(m, tea.KeyRight)
	watchPress(m, tea.KeyEnter)
	data = &db.QueryResult{Columns: []string{"id", "city", "tenant"}, Rows: [][]string{{"", "Belém", "x"}, {"", "Porto", "x"}}, Nulls: [][]bool{{false, false, false}, {true, false, false}}}
	next := func() {
		_, read := m.Update(watchDue{})
		m.Update(read())
		for _, size := range [][2]int{{8, 2}, {24, 6}, {31, 8}, {80, 14}} {
			resize(size[0], size[1])
		}
	}
	next()
	if r, c := m.grid.Cursor(); r != 0 || c != 1 || !m.grid.Detail() || !strings.Contains(resize(80, 14), "Belém") {
		t.Fatal("refresh lost composite key, field, or record focus")
	}
	data = &db.QueryResult{Columns: []string{"tenant", "id", "city"}, Rows: [][]string{{"y", "2", "Oslo"}}}
	next()
	if r, _ := m.grid.Cursor(); r != 1 || !m.grid.Detail() || !strings.Contains(resize(80, 14), "- gone") {
		t.Fatal("selected row vanished without a removal marker")
	}
	next()
	if r, _ := m.grid.Cursor(); r != 0 || m.grid.Detail() || !strings.Contains(resize(80, 14), "Oslo") {
		t.Fatal("detail silently switched keys")
	}
}

func TestRecordFocusLookupAndMouse(t *testing.T) {
	t.Setenv("LAZYDB_MOUSE", "1")
	m := testApp(t)
	m.focus(panelMain)
	m.tableview.SetLoading("public", "customers")
	data := &db.QueryResult{
		Columns:   []string{"id", "city", "city"},
		Rows:      [][]string{{"1", "Kyoto", strings.Repeat("東京", 42)}, {"2", "Porto", "Belém"}},
		Truncated: true,
	}
	m.tableview.SetData(data)
	m.tableview.SetPage(1)
	press := func(code rune) { step(&m, tea.KeyPressMsg{Code: code}) }
	press(tea.KeyEnter)
	step(&m, controlKey('k'))
	typeText(&m, "find field in record")
	press(tea.KeyEnter)
	typeText(&m, "q?1234/:fJ")
	step(&m, controlKey('k'))
	step(&m, tea.MouseWheelMsg{X: m.leftWidth() + 2, Y: 3, Button: tea.MouseWheelRight})
	if m.activePanel != panelMain || m.showHelp || m.picker != nil || m.filter != nil || !m.activeGrid().FindingField() {
		t.Fatal("field lookup leaked a browser or workspace shortcut")
	}
	step(&m, controlKey('u'))
	step(&m, tea.PasteMsg{Content: "CITY"})
	if s := checkFrame(t, &m, 32, 12); !strings.Contains(s, "/ Field  CITY") || !strings.Contains(s, "esc cancel") {
		t.Fatal(s)
	}
	press(tea.KeyEnter)
	for _, key := range []rune{'n', 'p'} {
		if step(&m, tea.KeyPressMsg{Code: key}) != nil {
			t.Fatalf("record action %q requested a page", key)
		}
	}
	if s := checkFrame(t, &m, 32, 12); !strings.Contains(s, "Row 1 · #3 city") || !strings.Contains(s, "←→ row") {
		t.Fatal(s)
	}
	before := m.View().Content
	step(&m, tea.MouseClickMsg{X: 4, Y: 2, Button: tea.MouseLeft, Mod: tea.ModShift})
	step(&m, tea.MouseWheelMsg{X: 4, Y: 3, Button: tea.MouseWheelDown})
	if m.filter != nil || m.View().Content == before || m.activeGrid().Data != data {
		t.Fatal("record wheel did not scroll locally or click reached grid header")
	}
	step(&m, tea.MouseWheelMsg{X: 4, Y: 1, Button: tea.MouseWheelRight})
	if r, _ := m.activeGrid().Cursor(); r != 0 {
		t.Fatal("wheel over tab bar moved records")
	}
	step(&m, tea.MouseWheelMsg{X: 4, Y: 3, Button: tea.MouseWheelRight})
	if s := checkFrame(t, &m, 85, 20); !strings.Contains(s, "Row 2 · #3 city") || !strings.Contains(s, "Belém") {
		t.Fatal(s)
	}
	press(tea.KeyEnter)
	if b := m.tableview.Bookmark(); b.Page != 1 || b.Row != 1 || b.Column != 2 || m.activeGrid().Detail() {
		t.Fatal("return changed page or source cell", b)
	}
	typeText(&m, "/")
	if !m.sidebar.Filtering() {
		t.Fatal("ordinary table search no longer focuses Explorer")
	}
}

func TestRecordSearchInSQLResults(t *testing.T) {
	m := testApp(t)
	typeText(&m, ":select 1")
	data := &db.QueryResult{Columns: []string{"id", "city"}, Rows: [][]string{{"1", "東京"}, {"2", "Porto"}}}
	m.queryeditor, _ = m.queryeditor.Update(queryeditor.QueryResultMsg{Result: data})
	step(&m, controlKey('o'))
	enter := tea.KeyPressMsg{Code: tea.KeyEnter}
	step(&m, enter)
	typeText(&m, "/VJf")
	step(&m, tea.KeyPressMsg{Code: tea.KeyEscape})
	typeText(&m, "/city")
	step(&m, enter)
	typeText(&m, "l")
	for _, size := range [][2]int{{32, 12}, {70, 22}, {125, 36}} {
		if s := checkFrame(t, &m, size[0], size[1]); !strings.Contains(s, "Row 2 · #2 city") || !strings.Contains(s, "Porto") {
			t.Fatal(s)
		}
	}
	top, _ := m.panelHeights()
	step(&m, tea.MouseWheelMsg{X: m.leftWidth() + 3, Y: top + 2, Button: tea.MouseWheelLeft})
	if _, row, _ := m.queryeditor.SelectedCell(); row != 1 {
		t.Fatal("scroll over SQL reached the record")
	}
	step(&m, tea.MouseWheelMsg{X: m.leftWidth() + 3, Y: m.height - 2, Button: tea.MouseWheelLeft})
	step(&m, enter)
	if got, r, c := m.queryeditor.SelectedCell(); got != data || r != 0 || c != 1 || !m.queryeditor.Browsing() || m.activeGrid().Detail() || m.queryeditor.SQL() != "select 1" {
		t.Fatal("record navigation changed draft or lost result selection")
	}
}

func TestLoadingTableLayoutAndFocus(t *testing.T) {
	t.Setenv("LAZYDB_MOUSE", "1")
	m := testApp(t)
	m.focus(panelMain)
	m.tableview.SetLoading("public", "customers")
	m.tableview.SetData(&db.QueryResult{Columns: []string{"id", "city"}, Rows: [][]string{{"11", "Tokyo"}, {"22", "Kyoto"}}})
	typeText(&m, "Pjl")
	before := m.tableview.Bookmark()
	m.tableview.SetLoading("public", "customers")
	m.tableview.Begin(before, true)
	step(&m, slowTableMsg{owner: m.session})
	for _, size := range [][2]int{{32, 12}, {48, 18}, {67, 21}, {68, 22}, {120, 40}} {
		screen := checkFrame(t, &m, size[0], size[1])
		if !strings.Contains(screen, "░") || !strings.Contains(screen, "◆ id") || !strings.Contains(screen, "ctrl+x") ||
			strings.Contains(screen, "Kyoto") || strings.Contains(screen, "RECORD") || m.activePanel != panelMain {
			t.Fatalf("bad loading frame at %v:\n%s", size, screen)
		}
	}
	for _, code := range []rune{'y', 'f', 'e', 's', '=', 'o', 'O', 'P', 'J', 'n', 'p', 'h', 'k', tea.KeyEnter} {
		if step(&m, tea.KeyPressMsg{Code: code}) != nil {
			t.Fatalf("placeholder handled key %q", code)
		}
	}
	m.focus(panelSidebar)
	for _, y := range []int{2, 3} {
		step(&m, tea.MouseClickMsg{X: m.leftWidth() + 2, Y: y, Button: tea.MouseLeft, Mod: tea.ModShift})
	}
	step(&m, tea.MouseWheelMsg{X: m.leftWidth() + 3, Y: 3, Button: tea.MouseWheelUp})
	g, _ := m.tableview.Record()
	if m.tableview.DataActive() || g.Data != nil || m.filter != nil || m.dialog != nil || m.tree != nil || m.activePanel != panelSidebar {
		t.Fatal("placeholder exposed data, handled input or stole focus")
	}
	step(&m, tableMsg{view: before, result: &db.QueryResult{Columns: []string{"id", "city"}, Rows: [][]string{{"11", "A"}, {"22", "B"}}}})
	after := m.tableview.Bookmark()
	if m.activePanel != panelSidebar || after.Pin != before.Pin || after.Row != before.Row || after.Column != before.Column {
		t.Fatalf("completion lost focus or selection: %+v", after)
	}
}

func TestEditHighlightKeepsSelectionAfterSort(t *testing.T) {
	m, dispatch := editApp(t)
	g := m.tableview.ColumnGrid()
	order := g.ColumnOrder()
	order[0].Hidden, order[1].Hidden = true, true
	order[0], order[2] = order[2], order[0]
	g.Arrange(order)
	m.tableview.TogglePin()
	dispatch(step(m, tea.KeyPressMsg{Code: 's'}))
	before := m.tableview.Bookmark()
	page := editRefresh(t, m, "東京")
	if !strings.Contains(ansi.Strip(m.tableview.View()), "apple") {
		t.Fatal("save modified the original snapshot before refresh")
	}
	if step(m, page()) == nil {
		t.Fatal("missing expiry after refresh")
	}
	g = m.tableview.ColumnGrid()
	// All three cells now read the same. Only A/2 moved from first to second.
	if g.EditHighlight == nil || g.EditHighlight.Row != 1 || g.EditHighlight.Column != 2 || g.ColumnPosition(2) != 0 || g.ColumnCount() != 2 {
		t.Fatal("highlight did not follow the hidden composite key and source column")
	}
	for _, size := range [][2]int{{32, 12}, {67, 21}, {80, 24}, {120, 40}} {
		checkFrame(t, m, size[0], size[1])
		after := m.tableview.Bookmark()
		if m.activePanel != panelMain || before.Row != after.Row || before.Column != after.Column || before.Pin != after.Pin || after.Query.Sort != "item" {
			t.Fatal("highlight changed focus, sort, pin or cursor")
		}
	}
	typeText(m, "l")
	if raw, ok := g.Selected(); !ok || raw != "2" || g.EditHighlight.Row != 1 || g.EditHighlight.Column != 2 {
		t.Fatal("navigation or copying followed the highlight")
	}
}

func demoApp(t *testing.T) (*Model, func(tea.Cmd)) {
	t.Helper()
	return connectedApp(t, db.DemoDSN)
}

func connectedApp(t *testing.T, dsn string) (*Model, func(tea.Cmd)) {
	t.Helper()
	return configuredApp(t, &config.Config{}, dsn)
}

func configuredApp(t *testing.T, cfg *config.Config, dsn string) (*Model, func(tea.Cmd)) {
	t.Helper()
	t.Setenv("LAZYDB_MOUSE", "1")
	t.Setenv("LAZYDB_REDUCE_MOTION", "1")
	var m Model
	if dsn == "" {
		m = New(cfg)
	} else {
		m = NewWithDSN(cfg, dsn)
	}
	t.Cleanup(func() { m.Close() })
	step(&m, tea.WindowSizeMsg{Width: 80, Height: 24})
	// Drive real database requests synchronously. Ignore motion timers and
	// terminal probes, which are owned by the Bubble Tea runtime.
	var dispatch func(tea.Cmd)
	dispatch = func(cmd tea.Cmd) {
		if cmd == nil {
			return
		}
		switch msg := cmd().(type) {
		case tea.BatchMsg:
			for _, c := range msg {
				dispatch(c)
			}
		case tabMsg:
			switch msg.msg.(type) {
			case response, queryeditor.ExecuteQueryMsg, tableview.FollowMsg, tableview.RequestPageMsg:
				dispatch(step(&m, msg))
			}
		case response, queryeditor.ExecuteQueryMsg, tableview.FollowMsg, tableview.RequestPageMsg:
			dispatch(step(&m, msg))
		}
	}
	dispatch(m.Init())
	return &m, dispatch
}

func TestDemoAndRelationshipNavigation(t *testing.T) {
	m, dispatch := demoApp(t)
	screen := ansi.Strip(m.View().Content)
	for _, s := range []string{"main.orders", "São Paulo", "GROUP BY", "5 rows", "› orders", "Marina", "Porto", "7 rows", "click city to filter"} {
		if !strings.Contains(screen, s) {
			t.Fatalf("missing %s in demo:\n%s", s, screen)
		}
	}
	// A delayed parent lookup cannot overwrite the next record.
	down := tea.KeyPressMsg{Code: tea.KeyDown}
	prior := step(m, down)
	if prior == nil {
		t.Fatal("missing preview request")
	}
	late := prior()
	dispatch(step(m, down))
	dispatch(step(m, late))
	screen = ansi.Strip(m.View().Content)
	if !strings.Contains(screen, "Akira") || strings.Contains(screen, "João") {
		t.Fatal(screen)
	}
	// City filters apply to the demo only. Locate the result in the real view.
	click := func(label string, from int) {
		t.Helper()
		for y, line := range strings.Split(ansi.Strip(m.View().Content), "\n") {
			if y < from {
				continue
			}
			if before, _, ok := strings.Cut(line, label); ok {
				dispatch(step(m, tea.MouseClickMsg{X: ansi.StringWidth(before), Y: y, Button: tea.MouseLeft}))
				return
			}
		}
		t.Fatalf("missing %q", label)
	}
	click("Belém", 17)
	screen = ansi.Strip(m.View().Content)
	if !strings.Contains(screen, "2 / 7 rows") || !strings.Contains(screen, "João") || !strings.Contains(screen, "107") || strings.Contains(screen, "101") {
		t.Fatal(screen)
	}
	step(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if g, _ := m.tableview.Record(); len(g.Data.Rows) != 7 {
		t.Fatal("escape must restore all orders")
	}
	typeText(m, ":f")
	if g, _ := m.tableview.Record(); len(g.Data.Rows) != 2 {
		t.Fatal("keyboard demo filter")
	}
	click("Belém", 17)
	if g, _ := m.tableview.Record(); len(g.Data.Rows) != 7 {
		t.Fatal("second click must clear the city")
	}
	click("↳ customers", 16)
	if g, _ := m.tableview.Record(); m.tableview.TableName() != "customers" || len(g.Data.Rows) != 1 || g.Data.Rows[0][0] != "1" {
		t.Fatal("inspector did not open table")
	}
	dispatch(step(m, tea.KeyPressMsg{Code: tea.KeyBackspace}))
	typeText(m, "4")
	screen = ansi.Strip(m.View().Content)
	if !strings.Contains(screen, "main.customers") || !strings.Contains(screen, "customer_id → customer_id") {
		t.Fatal(screen)
	}
	dispatch(step(m, tea.KeyPressMsg{Code: tea.KeyEnter}))
	if g, _ := m.tableview.Record(); m.tableview.TableName() != "customers" || len(g.Data.Rows) != 5 || !strings.Contains(ansi.Strip(m.View().Content), "Marina") {
		t.Fatal("did not follow foreign key")
	}
	dispatch(step(m, tea.KeyPressMsg{Code: tea.KeyBackspace}))
	sel, ok := m.sidebar.SelectedTable()
	if !ok || sel.Table != "orders" || m.tableview.TableName() != "orders" {
		t.Fatal("history and explorer diverged")
	}
	typeText(m, "b")
	if m.animating || m.leftWidth() != 0 {
		t.Fatal("reduced motion should snap immediately")
	}
	typeText(m, "/cust")
	if !m.sidebar.Filtering() || m.leftWidth() == 0 || m.activePanel != panelSidebar {
		t.Fatal("search did not reveal explorer")
	}
}

func TestRelationshipMapFocusAndWidths(t *testing.T) {
	m, dispatch := demoApp(t)
	press := func(code rune) { dispatch(step(m, tea.KeyPressMsg{Code: code})) }
	press('j')
	press('4')
	press(':')
	draft, row := m.queryeditor.SQL(), m.tableview.Bookmark()
	dispatch(startRelationshipMap(t, m))
	for _, w := range []int{32, 45, 67, 68, 80, 135} {
		view := checkFrame(t, m, w, 12)
		for _, label := range []string{"Relationship map", "main.orders", "main.customers", "customer_id → customer_id", "enter open", "esc close"} {
			if !strings.Contains(view, label) {
				t.Fatalf("missing %q at width %d\n%s", label, w, view)
			}
		}
		if strings.Contains(view, "──→") != (w >= 68) {
			t.Fatalf("wrong list/graph mode at %d\n%s", w, view)
		}
	}
	press(tea.KeyRight)
	if view := checkFrame(t, m, 32, 12); !strings.Contains(view, "Incoming") || !strings.Contains(view, "customer_id ← customer_id") {
		t.Fatalf("exploring a parent did not reverse the key\n%s", view)
	}
	step(m, tea.PasteMsg{Content: "changed"})
	press(tea.KeyF5)
	press(tea.KeyLeft)
	press('d')
	for _, size := range [][2]int{{32, 12}, {67, 24}, {68, 15}, {68, 16}, {80, 24}} {
		view := checkFrame(t, m, size[0], size[1])
		boxes := size[0] >= 68 && size[1] >= 16
		if !strings.Contains(view, "Relationship diagram") || !strings.Contains(view, "customer_id → customer_id") ||
			!strings.Contains(view, "esc close") || strings.Contains(view, "━━━→") != boxes {
			t.Fatalf("lost selection or wrong diagram layout at %v\n%s", size, view)
		}
	}
	press(tea.KeyEscape)
	if m.picker != nil || m.activePanel != panelQuery || m.queryeditor.SQL() != draft || m.cancelQuery != nil ||
		!m.tableview.ShowingLinks() || m.tableview.Bookmark().Row != row.Row || len(m.back) != 0 {
		t.Fatal("map stole focus, edited the draft or changed the underlying table")
	}
}

func TestRecordMotionResizeAndFocus(t *testing.T) {
	m, _ := configuredApp(t, &config.Config{Appearance: config.Appearance{RelatedPreview: new(false)}}, db.DemoDSN)
	m.reducedMotion = false
	typeText(m, "jl")
	for i, size := range [][2]int{{32, 12}, {40, 14}, {68, 22}, {80, 24}, {144, 44}} {
		checkFrame(t, m, size[0], size[1])
		key, row, col := 'o', 0, 0
		if i%2 != 0 {
			key, row, col = tea.KeyBackspace, 1, 1
		}
		tick := step(m, recordPage(t, m, key))
		lines := strings.Split(m.View().Content, "\n")
		if tick == nil || len(lines) != size[1] || m.activePanel != panelMain {
			t.Fatalf("incorrect focus or height at %v", size)
		}
		for _, line := range lines {
			if ansi.StringWidth(line) != size[0] {
				t.Fatalf("incorrect width at %v: %q", size, ansi.Strip(line))
			}
		}
		checkFrame(t, m, 53, 16)
		if step(m, tick()) != nil || m.recordMove != nil || m.activePanel != panelMain {
			t.Fatal("resize left motion running or stole focus")
		}
		if got := m.tableview.Bookmark(); got.Row != row || got.Column != col {
			t.Fatalf("resize moved the cursor at %v", size)
		}
	}
}

func TestAnimationFramesFitAndCanReverse(t *testing.T) {
	synctest.Test(t, testAnimationFramesFitAndCanReverse)
}

func testAnimationFramesFitAndCanReverse(t *testing.T) {
	t.Setenv("LAZYDB_REDUCE_MOTION", "")
	t.Setenv("NO_COLOR", "")
	t.Setenv("TERM", "xterm-256color")
	m := testApp(t)
	m.tableview.SetLoading("main", "orders")
	m.tableview.SetData(&db.QueryResult{Columns: []string{"id"}, Rows: [][]string{{"1"}}})
	m.tableview.SetForeignKeys([]db.ForeignKey{{Schema: "main", Table: "customers", Columns: []string{"customer_id"}, References: []string{"id"}}}, nil)
	settle := func() {
		t.Helper()
		frames := 0
		for ; m.animating && frames < 32; frames++ {
			step(&m, m.reveal)
			lines := strings.Split(m.View().Content, "\n")
			if len(lines) != m.height {
				t.Fatalf("frame %d height %d", frames, len(lines))
			}
			for _, line := range lines {
				if ansi.StringWidth(line) > m.width {
					t.Fatalf("overflow frame %d %q", frames, ansi.Strip(line))
				}
			}
		}
		if frames < 2 || m.animating {
			t.Fatalf("did not settle smoothly in %d frames", frames)
		}
	}
	typeText(&m, "b4")
	settle()
	if m.leftWidth() != 0 {
		t.Fatal("explorer still visible")
	}
	typeText(&m, "b")
	settle()
	typeText(&m, ":")
	step(&m, m.reveal)
	step(&m, m.reveal)
	step(&m, tea.KeyPressMsg{Code: tea.KeyEscape})
	settle()
	if m.queryHeight != 0 {
		t.Fatal("closing mid-animation left query visible")
	}
	typeText(&m, ":")
	settle()
	step(&m, tea.KeyPressMsg{Code: 'f', Mod: tea.ModCtrl})
	settle()
	if top, _ := m.panelHeights(); top != 0 {
		t.Fatal("editor did not expand")
	}
}

func TestSSHWorkspaceRouting(t *testing.T) {
	dir := t.TempDir()
	for _, env := range []string{"HOME", "USERPROFILE", "XDG_CONFIG_HOME", "APPDATA"} {
		t.Setenv(env, dir)
	}
	const url = "postgres://user:do_not_emit@database.invalid/db"
	t.Setenv("FIXTURE_URL", url)
	first := config.Connection{Name: "one", Env: "FIXTURE_URL", Production: true, SSH: &sshtunnel.Config{User: "user", Host: "jump.invalid", KnownHosts: filepath.Join(dir, "missing")}}
	second := first
	second.Name = "two"
	second.SSH = &sshtunnel.Config{User: "user", Host: "other.invalid"}
	cfg := &config.Config{History: true, Connections: []config.Connection{first, second}}
	m, dispatch := configuredApp(t, cfg, "")
	if m.ssh != first.SSH || !m.production || m.pool != nil || m.activePanel != panelSidebar {
		t.Fatal("startup lost the selected SSH profile")
	}
	if screen := ansi.Strip(m.View().Content); !strings.Contains(screen, "known_hosts") || strings.Contains(screen, "do_not_emit") {
		t.Fatal("expected safe SSH failure in workspace")
	}
	original := m.workspace
	step(m, controlKey('b'))
	dispatch(step(m, tea.KeyPressMsg{Code: 'c'}))
	if m.workspace == original || m.ssh != first.SSH || m.queries != original.queries || !m.production {
		t.Fatal("duplicate lost SSH settings")
	}
	dispatch(step(m, connmanager.ConnectionSelectedMsg{Conn: second}))
	if m.ssh != second.SSH || m.queries == original.queries {
		t.Fatal("equal DSNs on different SSH hosts must remain separate")
	}
	dispatch(step(m, connmanager.DemoMsg{}))
	if m.ssh != nil || m.pool == nil {
		t.Fatal("demo inherited SSH settings")
	}
	m.connections()
	for _, width := range []int{40, 80} {
		step(m, tea.WindowSizeMsg{Width: width, Height: 24})
		screen := m.View().Content
		if !strings.Contains(ansi.Strip(screen), "SSH") || strings.Contains(screen, "jump.invalid") {
			t.Fatal("connection list should show SSH without host details")
		}
		for _, line := range strings.Split(screen, "\n") {
			if ansi.StringWidth(line) > width {
				t.Fatalf("connection list overflowed width %d", width)
			}
		}
	}
	direct := NewWithDSN(cfg, url)
	defer direct.Close()
	if direct.ssh != nil || direct.queries == original.queries {
		t.Fatal("explicit DSN inherited the saved route or its history")
	}
}

func TestColumnPickerUnicodeResizeAndFocus(t *testing.T) {
	m := testApp(t)
	press := func(code rune) { step(&m, tea.KeyPressMsg{Code: code}) }
	m.tableview.SetLoading("main", "wide")
	names := []string{"id", "支店", "Cafe\u0301 👩‍💻", "raw\n\x1b[2J", "", "name", "name", "city", "total", "count", strings.Repeat("界", 50)}
	m.tableview.SetData(&db.QueryResult{Columns: names})
	press(tea.KeyF7)
	if m.columns != nil {
		t.Fatal("explorer opened a data picker")
	}
	m.focus(panelMain)
	press('2')
	press(tea.KeyF7)
	if m.columns != nil {
		t.Fatal("metadata opened a data picker")
	}
	press('1')
	press(tea.KeyF7)
	press(tea.KeyEnd)
	for _, size := range [][2]int{{32, 12}, {48, 16}, {59, 12}, {60, 12}, {68, 22}, {144, 44}, {32, 12}} {
		screen := checkFrame(t, &m, size[0], size[1])
		for _, want := range []string{"Columns", "11/11 shown", "界", "…", "reset", "esc cancel", "#11"} {
			if !strings.Contains(screen, want) || m.activePanel != panelMain {
				t.Fatalf("lost %q or focus at %v\n%s", want, size, screen)
			}
		}
	}
	press(tea.KeyHome)
	step(&m, tea.PasteMsg{Content: "Cafe\u0301 👩‍💻"})
	press(tea.KeyBackspace)
	if m.columns.filter != "Cafe\u0301 " || m.columns.count() != 1 {
		t.Fatal("backspace split a joined emoji or lost search")
	}
	press(tea.KeyBackspace)
	press(tea.KeyBackspace)
	if m.columns.filter != "Caf" {
		t.Fatal("backspace split a combining accent")
	}
	step(&m, controlKey('u'))
	press(tea.KeySpace)
	press(tea.KeyLeft)
	typeText(&m, "q?:#@")
	press(tea.KeyEnter)
	if !strings.Contains(checkFrame(t, &m, 80, 24), "No matches") || m.showHelp || m.showQuery || m.picker != nil {
		t.Fatal("no-match input escaped the picker")
	}
	press(tea.KeyEscape)
	if g := m.columnGrid(); m.columns != nil || g == nil || g.Projection() != nil || m.tableview.Bookmark().Column != 0 {
		t.Fatal("cancel applied a draft or moved focus")
	}
	step(&m, controlKey('k'))
	typeText(&m, "choose columns")
	press(tea.KeyEnter)
	if screen := checkFrame(t, &m, 80, 24); !strings.Contains(screen, "raw↵␛[2J") || !strings.Contains(screen, "(unnamed)") {
		t.Fatal(screen)
	}
	typeText(&m, "支店")
	press(tea.KeyEnter)
	if name, _ := m.tableview.Column(); name != "支店" || m.columns != nil || m.activePanel != panelMain {
		t.Fatal("empty page did not select the search hit")
	}
}

func TestColumnWidthKeysAndFocus(t *testing.T) {
	m := testApp(t)
	m.focus(panelMain)
	m.tableview.SetLoading("main", "データ")
	m.tableview.SetData(&db.QueryResult{
		Columns: []string{"ID", "支店", "Café 👩‍💻"},
		Rows:    [][]string{{"1", "東京駅", "a"}, {"2", "新宿", "é"}},
	})
	typeText(&m, "jl")
	pick := tea.KeyPressMsg{Code: tea.KeyF7}
	wider := tea.KeyPressMsg{Code: tea.KeyRight, Mod: tea.ModShift}
	narrower := tea.KeyPressMsg{Code: tea.KeyLeft, Mod: tea.ModShift}
	apply := tea.KeyPressMsg{Code: tea.KeyEnter}
	g := m.columnGrid()
	initial := g.ColumnWidth(m.width-m.leftWidth()-1, 1)
	step(&m, pick)
	step(&m, wider)
	if m.columns.order[1].Width != initial+2 || g.Projection() != nil {
		t.Fatal("width edit did not start at displayed size or escaped draft")
	}
	step(&m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if g.Projection() != nil {
		t.Fatal("cancel kept override")
	}
	step(&m, pick)
	typeText(&m, "支店")
	for range 80 {
		step(&m, narrower)
	}
	for _, width := range []int{32, 59, 60, 120} {
		screen := checkFrame(t, &m, width, 12)
		if !strings.Contains(screen, "width") || !strings.Contains(screen, "3 cells") || m.columns.filter != "支店" || m.activePanel != panelMain {
			t.Fatalf("width controls at %d:\n%s", width, screen)
		}
	}
	step(&m, apply)
	if value, ok := g.Selected(); !ok || value != "新宿" || g.ColumnOrder()[1].Width != 3 {
		t.Fatal("resizing changed source selection")
	}
	step(&m, pick)
	for range 80 {
		step(&m, wider)
	}
	step(&m, apply)
	for _, width := range []int{32, 67, 68, 150} {
		checkFrame(t, &m, width, 24)
		if row, col := g.Cursor(); row != 1 || col != 1 || g.ColumnOrder()[1].Width != 120 || m.activePanel != panelMain {
			t.Fatalf("resize changed selection or width at %d", width)
		}
	}
	step(&m, pick)
	step(&m, controlKey('a'))
	step(&m, wider)
	if m.columns.order[1].Width == 120 {
		t.Fatal("resize ignored draft auto width")
	}
	step(&m, controlKey('a'))
	step(&m, apply)
	if g.Projection() != nil {
		t.Fatal("auto did not restore measured sizing")
	}
}

func TestSQLTimeoutAndCancelledSubmission(t *testing.T) {
	t.Setenv("LAZYDB_REDUCE_MOTION", "1")
	synctest.Test(t, func(t *testing.T) {
		m := testApp(t)
		var stopped error
		pool := &recoveryDB{execute: func(ctx context.Context, _ func(*db.QueryResult) error) (*db.QueryResult, error) {
			<-ctx.Done()
			stopped = ctx.Err()
			return nil, stopped
		}}
		m.pool = pool
		typeText(&m, ":SELECT 1")
		delayed := step(&m, tea.KeyPressMsg{Code: tea.KeyF5})()
		step(&m, controlKey('x'))
		if !strings.Contains(checkFrame(t, &m, 32, 12), "Query cancelled") {
			t.Fatal("cancel before submission did not reach the editor")
		}
		// Submit the same SQL so only the request identity distinguishes it.
		retry := step(&m, tea.KeyPressMsg{Code: tea.KeyF5})
		if step(&m, delayed) != nil || m.cancelQuery != nil {
			t.Fatal("cancelled F5 consumed its replacement")
		}
		run := step(&m, retry())().(tea.BatchMsg)[0]
		reply := runAsync(run)
		synctest.Wait()
		typeText(&m, " + 3")
		time.Sleep(2 * time.Minute)
		synctest.Wait()
		if len(reply) != 1 || stopped != context.DeadlineExceeded || step(&m, <-reply) != nil ||
			m.cancelQuery != nil || m.running != 0 || len(pool.calls) != 1 || !m.statusbar.Failed() {
			t.Fatal("timeout did not release the reader and settle the tab")
		}
		for _, size := range [][2]int{{32, 12}, {32, 20}, {68, 20}, {120, 20}} {
			frame := checkFrame(t, &m, size[0], size[1])
			if !strings.Contains(frame, "Error: query deadline exceeded") || !strings.Contains(frame, "F12 reconnect") ||
				m.activePanel != panelQuery || m.queryeditor.SQL() != "SELECT 1 + 3" {
				t.Fatal(frame)
			}
		}
	})
}

func TestEmptyClientWorkspace(t *testing.T) {
	cfg := &config.Config{ActiveConnIndex: -1}
	if err := cfg.AddClient("東京", nil); err != nil {
		t.Fatal(err)
	}
	landing, _ := configuredApp(t, cfg, "")
	if view := checkFrame(t, landing, 32, 12); !strings.Contains(view, "東京") || !strings.Contains(view, "config.json") {
		t.Fatal(view)
	}
	m, _ := configuredApp(t, cfg, db.DemoDSN)
	m.queryeditor.SetQuery("SELECT 42")
	tab, focus := m.workspace, m.activePanel
	step(m, controlKey('b'))
	typeText(m, "s")
	enter := tea.KeyPressMsg{Code: tea.KeyEnter}
	step(m, enter)
	for _, size := range [][2]int{{32, 12}, {80, 24}} {
		view := checkFrame(t, m, size[0], size[1])
		if !strings.Contains(view, "Browse · 東京") || !strings.Contains(view, "No profiles") || !strings.Contains(view, "config.json") {
			t.Fatal(view)
		}
		if len(m.matches()) != 0 || step(m, enter) != nil || m.picker == nil || m.workspace != tab || m.queryeditor.SQL() != "SELECT 42" {
			t.Fatal("empty client exposed actions or changed the current tab")
		}
	}
	step(m, tea.KeyPressMsg{Code: tea.KeyBackspace})
	if m.picker == nil || m.picker.title != "Client workspaces" {
		t.Fatal("lost the workspace directory")
	}
	step(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.picker != nil || m.activePanel != focus {
		t.Fatal("closing the client directory changed focus")
	}
}

func TestClientIdentityAtNarrowWidths(t *testing.T) {
	cfg := clientFixture(t)
	cfg.Clients[0].Name = "東京北部事務所"
	m := NewWithDSN(cfg, "") // Explicit --conn selection.
	defer func() { m.Close() }()
	for range 3 {
		for _, width := range []int{32, 33, 48, 67, 68, 80, 144} {
			view := checkFrame(t, &m, width, 12)
			bar := strings.SplitN(view, "\n", 2)[0]
			if !strings.Contains(bar, "PROD") || !strings.Contains(bar, "東京") || !strings.Contains(bar, "/") || !strings.Contains(bar, "war") {
				t.Fatalf("missing client/profile at %d columns: %s", width, bar)
			}
		}
		m.addWorkspace(m.dsn)
	}
}

func TestSampleOverviewTable(t *testing.T) {
	m, _ := plainApp(t, &config.Config{}, db.DemoDSN)
	typeText(m, "ljP")
	m.production = true
	before := m.tableview.Bookmark()
	overviewCommand(t, m, "overview")
	checkCues(t, m, panelMain, "PROD", "> #2", "Table page 1", "7 rows loaded", "number", "esc close")
	overviewPress(t, m, 'j')
	checkCues(t, m, panelMain, "> #3", "number", "Distinct", "NULL", "Empty")
	overviewPress(t, m, tea.KeyEnter)
	checkCues(t, m, panelMain, "Column profile #3", "7 rows loaded", "esc back")
	view := checkFrame(t, m, 80, 36)
	for _, want := range []string{"Histogram", "[18.5, 35.46875)", "[137.28125, 154.25]", "Distribution", "1 #"} {
		if !strings.Contains(view, want) {
			t.Fatalf("missing %s\n%s", want, view)
		}
	}
	overviewPress(t, m, tea.KeyEscape)
	if frame := checkFrame(t, m, 32, 12); !strings.Contains(frame, "> #3") {
		t.Fatal(frame)
	}
	overviewPress(t, m, tea.KeyEscape)
	if m.dialog != nil || m.activePanel != panelMain || !reflect.DeepEqual(before, m.tableview.Bookmark()) || before.Column != 1 || before.Row != 1 {
		t.Fatal("lost table focus, pin or original cell")
	}
}

func TestColumnProfileTableFocusAndResize(t *testing.T) {
	cfg := &config.Config{Appearance: config.Appearance{Icons: new(false), Bold: new(false)}}
	m, _ := configuredApp(t, cfg, db.DemoDSN)
	m.production = true
	m.vimEnabled = true
	const draft = "SELECT 'draft'"
	m.queryeditor.SetQuery(draft)
	label := "東京👩‍💻Cafe\u0301\n\x1b[31m"
	value := "東京\tCafe\u0301\n\x1b[31m"
	m.tableview.SetPage(1)
	m.tableview.SetData(&db.QueryResult{
		Columns: []string{"id", label}, Truncated: true,
		Rows: [][]string{{"1", value}, {"2", value}, {"3", strings.Repeat("大", 1000)}},
	})
	typeText(m, "ljP")
	before := m.tableview.Bookmark()
	step(m, tea.KeyPressMsg{Code: tea.KeyF1})
	if help := ansi.Strip(m.View().Content); !strings.Contains(help, "ctrl+k") || !strings.Contains(help, "stats") || !strings.Contains(help, "column profile in palette") {
		t.Fatal(help)
	}
	step(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	profileCommand(t, m, "stats")
	for _, w := range []int{32, 37, 48, 67, 68, 81, 120} {
		view := checkFrame(t, m, w, 12)
		for _, want := range []string{"PROD", "#2", "Table page 2", "truncated", "Sample", "3 rows loaded", "up/down", "esc close"} {
			if !utf8.ValidString(view) || !strings.Contains(view, want) {
				t.Fatalf("missing %q at width %d\n%s", want, w, view)
			}
		}
	}
	if step(m, tea.KeyPressMsg{Code: tea.KeyPgDown}) != nil || m.dialog.offset == 0 {
		t.Fatal("page down should scroll the profile without scheduling any work")
	}
	step(m, tea.KeyPressMsg{Code: tea.KeyEnd})
	if v := checkFrame(t, m, 80, 24); !strings.Contains(v, "東京👩‍💻Cafe\u0301↵␛[31m") ||
		!strings.Contains(v, "2  \"東京\\tCafe\u0301\\n\\x1b[31m\"") || !strings.Contains(v, "1  Other") {
		t.Fatal(v)
	}
	step(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.dialog != nil || m.activePanel != panelMain || m.queryeditor.SQL() != draft ||
		!reflect.DeepEqual(m.tableview.Bookmark(), before) || before.Column != 1 || before.Row != 1 || before.Pin != label {
		t.Fatal("profile changed focus, SQL draft, selection or pin")
	}
}

type cockroachTestPool struct{ db.Backend }

func (cockroachTestPool) Driver() string { return "cockroachdb" }

func TestCockroachBrowserActions(t *testing.T) {
	m, _ := demoApp(t)
	m.pool = cockroachTestPool{m.pool}
	for _, width := range []int{48, 80, 120} {
		step(m, tea.WindowSizeMsg{Width: width, Height: 24})
		help := ansi.Strip(strings.Join(m.helpLines(), "\n"))
		if strings.Contains(help, "edit cell") {
			t.Fatal("unsupported CockroachDB action in help")
		}
		entries, _ := m.paletteSource()
		for _, e := range entries {
			if e.action == "plan" {
				t.Fatal("unsupported CockroachDB plan in palette")
			}
		}
		for _, binding := range m.sqlKeys() {
			if binding.Help().Key == "F4" || binding.Help().Desc == "plan" {
				t.Fatal("advertised a CockroachDB query plan")
			}
		}
		if !strings.Contains(help, "mask fields") {
			t.Fatal("missing export mask shortcut")
		}
		before := m.activePanel
		m.startEdit()
		if m.dialog == nil || m.dialog.mode != messageDialog || m.dialog.title != "Read-only connection" {
			t.Fatal("CockroachDB edit opened a writable dialog")
		}
		for _, line := range strings.Split(m.View().Content, "\n") {
			if ansi.StringWidth(line) > width {
				t.Fatalf("read-only dialog exceeds %d columns", width)
			}
		}
		step(m, tea.KeyPressMsg{Code: tea.KeyEscape})
		if m.activePanel != before || m.dialog != nil {
			t.Fatal("lost table focus")
		}
	}
}

func TestPalettePreviewFocusAndWidths(t *testing.T) {
	m, drive := plainApp(t, &config.Config{Snippets: map[string]string{"東京": "SELECT 'snippet-only'"}}, db.DemoDSN)
	typeText(m, ":")
	m.production = true
	const draft = "SELECT 'draft-only'"
	m.queryeditor.SetQuery(draft)
	before, table := m.queryeditor.Results(), m.currentTable()
	idle := func(msg tea.Msg) {
		t.Helper()
		if step(m, msg) != nil || m.dialog != nil || m.hasRunningSQL() || m.activePanel != panelQuery {
			t.Fatalf("preview scheduled work, changed focus or opened a dialog for %v", msg)
		}
	}
	idle(controlKey('k'))
	idle(tea.KeyPressMsg{Code: tea.KeyDown})
	idle(tea.KeyPressMsg{Code: tea.KeyUp})
	for _, item := range []struct{ filter, target, effect string }{
		{"main.customers", "main.customers", "Load the first table page"},
		{"東京", "東京", "Insert SQL without running"},
		{"export table page as csv", "Page 1", "Review CSV and masks"},
		{"saved reports", "Saved reports", "List report templates"},
		{"report center", "Report Center", "Browse local outcomes"},
		{"current statement", "Selection", "Review SQL before running"},
	} {
		idle(controlKey('u'))
		idle(tea.PasteMsg{Content: item.filter})
		checkCues(t, m, panelQuery, "Preview", "PROD", "READ ONLY", item.target, item.effect)
	}
	if !strings.Contains(ansi.Strip(m.View().Content), "F6") {
		t.Fatal("narrow selection lost the statement shortcut")
	}
	idle(controlKey('y'))
	idle(tea.PasteMsg{Content: "no such command"})
	idle(tea.KeyPressMsg{Code: tea.KeyEnter})
	if view := checkFrame(t, m, 120, 30); !strings.Contains(view, "No matches") || strings.Contains(view, "Review SQL before running") {
		t.Fatal("stale preview", view)
	}
	idle(tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.picker != nil || m.currentTable() != table || m.queryeditor.SQL() != draft || m.queryeditor.Results() != before {
		t.Fatal("cancellation changed the table, draft or results")
	}
	idle(controlKey('k'))
	idle(tea.PasteMsg{Content: "current statement"})
	drive(step(m, tea.KeyPressMsg{Code: tea.KeyEnter}))
	if m.dialog == nil || m.dialog.mode != runDialog || m.dialog.sql != draft || m.hasRunningSQL() {
		t.Fatal("selecting a statement skipped production review")
	}
}

func TestPaletteRankFocusAndWidths(t *testing.T) {
	m, drive := plainApp(t, &config.Config{Keybindings: map[string]string{"filter": "w", "preview": "v"}}, db.DemoDSN)
	key := bookmarkKeys(m, drive)
	open, clear := controlKey('k'), controlKey('u')
	check := func(action string, focus panel, cues ...string) {
		t.Helper()
		checkCues(t, m, focus, cues...)
		rows := m.matches()
		if m.picker.row >= len(rows) || rows[m.picker.row].action != action || m.hasRunningSQL() || m.dialog != nil {
			t.Fatalf("expected %s highlighted without executing it", action)
		}
	}
	key(open, tea.KeyDown)
	check("record", panelMain, "> View record", "READ ONLY")
	key("filter")
	check("filter", panelMain, "> Filter column", "Choose a filter condition")
	if m.palettePreview(m.matches()[0]).shortcut != "w" {
		t.Fatal("ranked filter lost its remapped shortcut")
	}
	key(clear, "export")
	check("page", panelMain, "> Export", "Review CSV and masks")
	key(tea.KeyEscape, ":", open, tea.KeyDown)
	check("complete", panelQuery, "> Complete SQL")
	key(tea.KeyEscape)
	const draft = "SELECT '東京'; SELECT 2"
	m.queryeditor.SetQuery(draft)
	for range "SELECT 2" {
		key(tea.KeyPressMsg{Code: tea.KeyLeft, Mod: tea.ModShift})
	}
	key(open, tea.KeyDown)
	check("format", panelQuery, "> Format SQL", "Review formatted SQL")
	key(tea.KeyEscape, controlKey('o'), open, tea.KeyDown)
	check("result-sql", panelQuery, "> Show SQL", "Show the submitted SQL")
	if m.palettePreview(m.matches()[m.picker.row]).shortcut != "v" {
		t.Fatal("result preview lost its remapped shortcut")
	}
	key("export")
	check("results", panelQuery, "> Export", "Review CSV and masks")
	key(clear, "Export table page as CSV")
	check("page", panelQuery, "> Export", "Page 1")
	m.production = true
	key(tea.KeyEscape, tea.KeyEscape, open, "current statement", tea.KeyEnter)
	if m.dialog == nil || m.dialog.mode != runDialog || m.dialog.sql != "SELECT 2" || m.queryeditor.SQL() != draft || m.hasRunningSQL() {
		t.Fatal("palette lost the selected text or skipped production review")
	}
}

func TestSQLBufferPaletteFocusAndHelp(t *testing.T) {
	m, drive := plainApp(t, &config.Config{}, db.DemoDSN)
	key := bookmarkKeys(m, drive)
	for _, a := range bufferActions {
		key(controlKey('k'), a.title)
		if rows := m.matches(); len(rows) == 0 || rows[0].action != a.action || rows[0].detail != "ctrl+b "+a.key {
			t.Fatalf("missing palette action %q", a.title)
		}
		checkFrame(t, m, 32, 12)
		key(tea.KeyEnter)
		switch a.action {
		case "buffer-new":
			if m.activePanel != panelQuery || !m.showQuery || len(m.buffers) != 2 {
				t.Fatal("new buffer did not focus the editor")
			}
			key("SELECT '東京'")
		case "buffer-switch":
			if m.picker == nil || m.picker.row != 1 || !strings.Contains(checkFrame(t, m, 32, 12), "*Draft 2") {
				t.Fatal("switcher did not identify current draft")
			}
			key(tea.KeyEscape)
		default:
			if m.dialog == nil {
				t.Fatalf("missing dialog for %q", a.title)
			}
			for _, w := range []int{32, 48, 68, 120} {
				checkFrame(t, m, w, 12)
			}
			key(tea.KeyEscape)
		}
	}
	if m.activePanel != panelQuery || m.queryeditor.SQL() != "SELECT '東京'" || m.queryeditor.Running() {
		t.Fatal("palette stole focus, changed the draft or executed it")
	}
	key(tea.KeyF1)
	help := ansi.Strip(strings.Join(m.helpLines(), "\n"))
	for _, a := range bufferActions {
		if !strings.Contains(help, a.title) {
			t.Fatalf("missing help for %q", a.title)
		}
	}
}

func TestThemeEditorFocusAndWidths(t *testing.T) {
	const name = "東京北部事務所 👩‍💻"
	m := themeFixture(t, &config.Config{AppearanceProfile: name, AppearanceProfiles: map[string]config.Appearance{name: {Theme: "terminal"}}})
	m.focus(panelMain)
	editTheme(t, m)
	for _, size := range [][2]int{{32, 12}, {33, 13}, {49, 18}, {67, 24}, {68, 12}, {80, 18}, {80, 20}, {144, 44}} {
		step(m, tea.KeyPressMsg{Code: tea.KeyHome})
		for _, setting := range themeSettings {
			view := checkFrame(t, m, size[0], size[1])
			if !utf8.ValidString(view) || !strings.Contains(view, "東京") || !strings.Contains(view, "› "+setting) ||
				!strings.Contains(view, "ctrl+s save") || !strings.Contains(view, "esc cancel") || m.activePanel != panelMain {
				t.Fatalf("%dx%d lost target, focus or controls for %s\n%s", size[0], size[1], setting, view)
			}
			step(m, tea.KeyPressMsg{Code: tea.KeyDown})
		}
	}
	step(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.activePanel != panelMain || m.themeEditor != nil {
		t.Fatal("did not return to the grid")
	}
}

func TestSQLDiagnosticPresentation(t *testing.T) {
	t.Setenv("LAZYDB_REDUCE_MOTION", "1")
	m := testApp(t)
	const sql = "SELECT '東京',\n  bad"
	pool := &recoveryDB{execute: func(context.Context, func(*db.QueryResult) error) (*db.QueryResult, error) {
		return nil, &pgconn.PgError{Code: "42703", Position: 16, Message: "private\x1b[2J", Hint: "private"}
	}}
	m.pool = pool
	typeText(&m, ":")
	if cmd := step(&m, startSQL(t, &m, sql)()); cmd != nil || m.activePanel != panelQuery ||
		!m.statusbar.Failed() || len(pool.calls) != 1 || pool.calls[0] != sql || m.queryeditor.SQL() != sql {
		t.Fatal("failure changed focus, changed SQL or scheduled more work")
	}
	for _, size := range [][2]int{{32, 12}, {68, 20}, {120, 30}} {
		view := checkFrame(t, &m, size[0], size[1])
		if strings.Contains(view, "private") || !strings.Contains(view, "line 2, column 3") {
			t.Fatal(view)
		}
	}
	typeText(&m, "x")
	if m.queryeditor.SQL() != "SELECT '東京',\n  xbad" {
		t.Fatal("cursor did not move to the failing character")
	}
}

func TestHomeReturnsToEditorAndHandlesNarrowFrames(t *testing.T) {
	m, _ := plainApp(t, &config.Config{Home: true}, db.DemoDSN)
	if m.home != nil || m.queryeditor.Results() == nil {
		t.Fatal("an explicit demo must retain the normal launch")
	}
	typeText(m, ":")
	m.queryeditor.SetQuery("SELECT 'private draft'")
	original, results := m.sqlBuffer, m.queryeditor.Results()
	step(m, controlKey('k'))
	typeText(m, "home")
	step(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	checkCues(t, m, panelQuery, "Home", "[Profiles]", "> Explore the demo", "esc back")
	if view := m.View().Content; view != ansi.Strip(view) || strings.Contains(view, "private draft") {
		t.Fatal("Home exposed a draft or emitted style with NO_COLOR")
	}
	step(m, tea.KeyPressMsg{Code: tea.KeyF5})
	step(m, tea.PasteMsg{Content: "ignored"})
	step(m, tea.MouseClickMsg{X: 4, Y: 4, Button: tea.MouseLeft})
	step(m, controlKey('c'))
	if m.quitPrompt == nil {
		t.Fatal("Home skipped the draft warning")
	}
	esc := tea.KeyPressMsg{Code: tea.KeyEscape}
	step(m, esc)
	typeText(m, "/qcs")
	checkCues(t, m, panelQuery, "No matches", "qcs_", "esc cancel")
	step(m, esc)
	step(m, esc)
	typeText(m, "!")
	if m.home != nil || m.activePanel != panelQuery || m.sqlBuffer != original || m.queryeditor.SQL() != "SELECT 'private draft'!" ||
		m.queryeditor.Results() != results || m.cancelQuery != nil || m.queryeditor.Running() {
		t.Fatal("Home changed the draft, results or keyboard focus")
	}
}

func TestSQLSplitFocusAndWidths(t *testing.T) {
	m, drive := plainApp(t, &config.Config{}, db.DemoDSN)
	key := bookmarkKeys(m, drive)
	prefix := controlKey('b')
	back := tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift}
	left := m.sqlBuffer
	left.queryeditor.SetQuery(strings.Repeat("-- lines\n", 40) + "SELECT '左端'")
	checkFrame(t, m, 144, 40)
	key(prefix, "v", tea.PasteMsg{Content: "SELECT '東京 👩‍💻 Cafe\u0301'"}, tea.KeyLeft)
	right := m.sqlBuffer
	if left == right || m.activePanel != panelQuery || len(m.buffers) != 2 || m.split.other != left {
		t.Fatal("split did not focus a new buffer on the right")
	}
	frame := func(w, h int, want ...string) {
		t.Helper()
		view := checkFrame(t, m, w, h)
		for _, line := range strings.Split(view, "\n") {
			if !utf8.ValidString(line) || ansi.StringWidth(line) != w {
				t.Fatalf("invalid row at %dx%d: %q", w, h, line)
			}
		}
		for _, s := range want {
			if !strings.Contains(view, s) {
				t.Fatalf("missing %q at %dx%d\n%s", s, w, h, view)
			}
		}
		if m.animating || m.hasRunningSQL() || left.queryeditor.Running() || right.queryeditor.Running() {
			t.Fatal("layout change started animation or SQL")
		}
	}
	frame(144, 40, "SQL L *Draft 1", "> SQL R *Draft 2", "左端", "東京 👩‍💻 Cafe\u0301")
	key(back, tea.KeyLeft, "!", tea.KeyTab, "?")
	if m.sqlBuffer != right || !strings.HasSuffix(left.queryeditor.SQL(), "左端!'") || right.queryeditor.SQL() != "SELECT '東京 👩‍💻 Cafe\u0301?'" {
		t.Fatal("Tab moved a cursor or edited the wrong buffer")
	}
	key(tea.KeyTab)
	if m.activePanel != panelSidebar {
		t.Fatal("Tab did not leave the right pane")
	}
	key(tea.KeyTab, tea.KeyTab)
	if m.activePanel != panelQuery || m.sqlBuffer != left {
		t.Fatal("forward traversal did not enter the left pane")
	}
	key(back, back, back)
	if m.activePanel != panelQuery || m.sqlBuffer != right {
		t.Fatal("reverse traversal did not enter the right pane")
	}

	origin := m.sqlDivider()
	key(prefix, ">", prefix, ">")
	changed := m.sqlDivider()
	if changed != origin+8 || m.activeGridWidth() != m.width-m.leftWidth()-changed-2 {
		t.Fatal("keyboard resize missed the active result grid")
	}
	key(prefix, "v")
	frame(144, 40, "> SQL R", "^B v restore")
	if strings.Contains(ansi.Strip(m.View().Content), "SQL L") || m.sqlDivider() != 0 {
		t.Fatal("collapsed split still shows a second pane")
	}
	key(prefix, tea.KeyTab, prefix, "v")
	frame(144, 40, "> SQL L", "SQL R", "左端!")
	if m.sqlDivider() != changed || m.sqlBuffer != left {
		t.Fatal("restore changed side or ratio")
	}
	frame(32, 12, "> SQL L", "needs 65 cols")
	key(prefix, tea.KeyTab)
	frame(64, 20, "> SQL R", "東京")
	frame(65, 20, "SQL L", "> SQL R", "左端!")
	frame(80, 24, "ctrl+f show split")
	key(controlKey('f'))
	frame(80, 24, "SQL L", "> SQL R")
	key(controlKey('f'))
	frame(144, 40, "SQL L", "> SQL R")
	if m.sqlDivider() != changed {
		t.Fatal("narrow fallback overwrote the preferred ratio")
	}
	key(prefix, "r")
	if m.sqlDivider() != origin {
		t.Fatal("reset did not center the SQL divider")
	}
}
