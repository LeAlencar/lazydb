package tui

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/tui/components/connmanager"
)

func bookmarkKeys(m *Model, dispatch func(tea.Cmd)) func(...tea.Msg) {
	return func(keys ...tea.Msg) {
		for _, key := range keys {
			switch v := key.(type) {
			case string:
				for _, r := range v {
					dispatch(step(m, tea.KeyPressMsg{Code: r, Text: string(r)}))
				}
			case rune:
				dispatch(step(m, tea.KeyPressMsg{Code: v}))
			default:
				dispatch(step(m, key))
			}
		}
	}
}

func TestBookmarkKeyboardFlow(t *testing.T) {
	_, path := sessionFixture(t)
	file := filepath.Join(filepath.Dir(path), "bookmarks.db")
	m, drive := demoApp(t)
	key := bookmarkKeys(m, drive)
	const query = "SELECT id, status, total\nFROM orders WHERE status = {{status:text}} AND total >= {{minimum:int}}\nORDER BY id;"
	const name = "Vendas 東京"
	const draft = "SELECT 'não salvo'\n  AS draft"
	previous := m.queryeditor.Results()
	key(":", controlKey('r'), tea.PasteMsg{Content: query})
	save := func() { key(controlKey('k'), "save query bookmark", tea.KeyEnter) }
	save()
	if view := checkFrame(t, m, 88, 24); !strings.Contains(view, "plain text") || !strings.Contains(view, "bookmarks.db") {
		t.Fatal("missing storage warning", view)
	}
	key(tea.KeyEnter, "../bad", tea.KeyEnter)
	if m.dialog == nil || m.dialog.bookmark.stage != bookmarkName {
		t.Fatal("accepted an invalid name")
	}
	key(controlKey('u'), name, tea.KeyEnter, "Sales/地域", tea.KeyEnter, "Weekly revenue", tea.KeyEnter)
	for _, size := range [][2]int{{32, 12}, {44, 18}, {96, 32}} {
		if view := checkFrame(t, m, size[0], size[1]); !strings.Contains(view, "plain text") || !strings.Contains(view, "save") {
			t.Fatal(view)
		}
	}
	key(tea.KeyEnter, tea.PasteMsg{Content: "ctrl+y"}, tea.KeyEscape)
	if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) || m.dialog != nil || m.queryeditor.SQL() != query {
		t.Fatal("cancel wrote or changed draft", err)
	}
	save()
	key(name, tea.KeyEnter, "Sales/地域", tea.KeyEnter, "Weekly revenue", tea.KeyEnter, controlKey('y'))
	if m.dialog != nil || m.queryeditor.Results() != previous || m.cancelQuery != nil || m.cfg.History {
		t.Fatal("save ran SQL or enabled history")
	}
	save()
	key("vendas 東京", tea.KeyEnter, tea.KeyEnter, tea.KeyEnter, controlKey('y'))
	if m.dialog == nil || !strings.Contains(ansi.Strip(m.View().Content), "Duplicate") {
		t.Fatal("duplicate name accepted")
	}
	key(tea.KeyEscape, controlKey('r'), controlKey('y'), tea.PasteMsg{Content: draft}, tea.KeyEscape)
	origin := m.activePanel
	review := func() {
		t.Helper()
		key(controlKey('b'), "m", "東京", tea.KeyEnter)
		if m.dialog == nil || m.dialog.bookmark == nil || m.dialog.bookmark.stage != bookmarkReview {
			t.Fatal("missing review", ansi.Strip(m.View().Content))
		}
	}
	key(controlKey('k'), "bookmarks", tea.KeyEnter, "地域")
	if len(m.matches()) != 1 {
		t.Fatal("folder search failed")
	}
	key(controlKey('u'), "weekly")
	if len(m.matches()) != 1 {
		t.Fatal("description search failed")
	}
	key(tea.KeyEnter)
	view := checkFrame(t, m, 110, 32)
	for _, want := range []string{name, "Sales/地域", "Weekly revenue", "{{status:text}}", "F5 run", "ctrl+d delete"} {
		if !strings.Contains(view, want) {
			t.Fatalf("missing %q\n%s", want, view)
		}
	}
	key(tea.KeyEnter, tea.KeyEnter)
	if m.dialog == nil || m.dialog.bookmark.stage != bookmarkReplace || m.queryeditor.SQL() != draft {
		t.Fatal("no replacement guard")
	}
	key(tea.KeyEscape)
	if m.activePanel != origin || m.queryeditor.SQL() != draft || m.queryeditor.Results() != previous || m.cancelQuery != nil {
		t.Fatal("cancel lost unsaved work")
	}

	review()
	key(tea.KeyF5, "paid", tea.KeyEnter, "50", tea.KeyEnter)
	if m.dialog == nil || m.dialog.bookmark.stage != bookmarkRun || m.cancelQuery != nil || m.queryeditor.Results() != previous {
		t.Fatal("missing run review")
	}
	key(controlKey('y'))
	result := m.queryeditor.Results()
	if m.queryeditor.SQL() != draft || result == nil || len(result.Rows) != 4 || result.Rows[0][0] != "101" || result.Rows[3][0] != "106" {
		t.Fatalf("demo run changed draft or returned the wrong rows: %+v", result)
	}
	review()
	key(tea.KeyEnter)
	m.queryeditor.SetQuery("changed while confirming")
	key(controlKey('y'))
	if m.queryeditor.SQL() != "changed while confirming" {
		t.Fatal("stale review overwrote a newer draft")
	}
	key(tea.KeyEscape)
	review()
	key(tea.KeyEnter, controlKey('y'))
	if m.dialog != nil || m.queryeditor.SQL() != query || m.activePanel != panelQuery || m.queryeditor.Results() != result || m.cancelQuery != nil {
		t.Fatal("open did not restore the exact template without executing")
	}
	key(tea.KeyF5)
	if m.dialog == nil || m.dialog.bookmark.stage != bookmarkValue {
		t.Fatal("F5 sent raw markers")
	}
	key(tea.KeyEscape)
	review()
	key(controlKey('d'), tea.KeyEnter, tea.KeyEscape)
	review()
	key(controlKey('d'), controlKey('y'), controlKey('b'), "m")
	if len(m.matches()) != 0 || m.queryeditor.SQL() != query || m.queryeditor.Results() != result {
		t.Fatal("delete changed editor or left bookmark")
	}
}

func TestBookmarksBindAndProtectProduction(t *testing.T) {
	cfg, path := sessionFixture(t)
	cfg.Session = config.Session{}
	cfg.History = true
	cfg.Connections[0].Production = true
	m, drive := configuredApp(t, cfg, "")
	key := bookmarkKeys(m, drive)
	const query = "SELECT {{n:int}}, {{tag:text}}, {{yes:bool}}, {{d:date}}, {{month:month}}, {{tag:text}}"
	const value = "O'Brien = 東京'; DELETE FROM Inventory; --"
	key(":", tea.PasteMsg{Content: query}, tea.KeyF5)
	for _, width := range []int{32, 67, 90} {
		if view := checkFrame(t, m, width, 16); !strings.Contains(view, "PROD") || !strings.Contains(view, "n · int") {
			t.Fatal(view)
		}
	}
	key("9223372036854775808", tea.KeyEnter)
	if m.dialog == nil || !strings.Contains(m.dialog.lines[0], "Invalid int") {
		t.Fatal("accepted invalid int")
	}
	key(controlKey('u'), "-7", tea.KeyEnter, tea.PasteMsg{Content: "bad\nvalue"})
	if m.dialog.input.Value() != "" {
		t.Fatal("silently flattened pasted value")
	}
	key(tea.PasteMsg{Content: value}, tea.KeyEnter, "yes", tea.KeyEnter, controlKey('u'), "true", tea.KeyEnter,
		"2023-02-29", tea.KeyEnter, controlKey('u'), "2024-02-29", tea.KeyEnter, "2024-13", tea.KeyEnter,
		controlKey('u'), "2024-12", tea.KeyEnter)
	const sql = "SELECT ?, ?, ?, ?, ?, ?"
	if m.dialog == nil || m.dialog.sql != sql || !reflect.DeepEqual(m.dialog.bookmark.args, []any{int64(-7), value, true, "2024-02-29", "2024-12", value}) {
		t.Fatal("incorrect bound statement or args")
	}
	view := checkFrame(t, m, 112, 34)
	for _, want := range []string{"PROD", "Run SQL on production?", m.statusbar.Connection(), sql, value, "ctrl+y run"} {
		if !strings.Contains(view, want) {
			t.Fatal("missing confirmation detail", want, view)
		}
	}
	key(tea.KeyEnter, tea.PasteMsg{Content: "ctrl+y"}, controlKey('b'), "c", tea.KeyEscape)
	if m.cancelQuery != nil || len(m.tabs) != 1 || m.queryeditor.Results() != nil || m.queryeditor.SQL() != query {
		t.Fatal("production prompt leaked a command")
	}
	key(tea.KeyF6, "4", tea.KeyEnter, tea.PasteMsg{Content: value}, tea.KeyEnter, "false", tea.KeyEnter, "2024-02-29", tea.KeyEnter, "2024-01", tea.KeyEnter, controlKey('y'))
	result := m.queryeditor.Results()
	if result == nil || len(result.Rows) != 1 || result.Rows[0][1] != value || result.Rows[0][5] != value || m.queryeditor.ResultSQL() != sql {
		t.Fatal("wrong result or recorded values", result)
	}
	const write = "DELETE FROM Inventory WHERE ID = {{id:int}}"
	key(controlKey('r'), controlKey('y'), tea.PasteMsg{Content: write}, tea.KeyF5, "1", tea.KeyEnter, controlKey('y'))
	if view := ansi.Strip(m.View().Content); !strings.Contains(view, "Read-only query failed") {
		t.Fatal("write accepted", view)
	}
	if count, err := m.pool.CountRows(t.Context(), "main", "Inventory"); err != nil || count != 2 {
		t.Fatal("modified writable database", count, err)
	}
	for _, file := range []string{"history.db", "bookmarks.db"} {
		if _, err := os.Stat(filepath.Join(filepath.Dir(path), file)); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("typed run created a persistence file", file)
		}
	}
}

func TestBookmarkProfileIsolation(t *testing.T) {
	cfg, path := sessionFixture(t)
	cfg.Session = config.Session{}
	m, drive := configuredApp(t, cfg, "")
	key := bookmarkKeys(m, drive)
	const query = "SELECT Kind FROM Inventory WHERE ID = {{id:int}}"
	key(":", tea.PasteMsg{Content: query}, controlKey('k'), "save query bookmark", tea.KeyEnter,
		"By number", tea.KeyEnter, tea.KeyEnter, tea.KeyEnter, controlKey('y'))
	if m.dialog != nil {
		t.Fatal(ansi.Strip(m.View().Content))
	}
	drive(step(m, connmanager.ConnectionSelectedMsg{Conn: cfg.Connections[1]}))
	key(controlKey('b'), "m")
	if m.picker == nil || len(m.matches()) != 0 {
		t.Fatal("bookmark leaked to same-DSN alias")
	}
	key(tea.KeyEscape, controlKey('b'), "1", controlKey('b'), "c", controlKey('b'), "m")
	if m.picker == nil || len(m.matches()) != 1 {
		t.Fatal("duplicate lost profile")
	}
	next, dispatch := configuredApp(t, cfg, "")
	press := bookmarkKeys(next, dispatch)
	press(controlKey('b'), "m", tea.KeyEnter, tea.KeyEnter)
	if next.queryeditor.SQL() != query || next.dialog != nil || next.cancelQuery != nil || next.queryeditor.Results() != nil {
		t.Fatal("empty draft restore failed")
	}
	press(tea.KeyF5, "1", tea.KeyEnter, controlKey('y'))
	if result := next.queryeditor.Results(); result == nil || result.Rows[0][0] != "blue" {
		t.Fatal("wrong profile results")
	}
	data, err := os.ReadFile(filepath.Join(filepath.Dir(path), "bookmarks.db"))
	if err != nil || !bytes.Contains(data, []byte(query)) {
		t.Fatal("missing template", err)
	}
	for _, marker := range []string{"private-target", "private-row", "warehouse", "SESSION_FIXTURE", "sqlite:", "blue"} {
		if bytes.Contains(data, []byte(marker)) {
			t.Fatal("persisted a connection or result")
		}
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(path), "history.db")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("bookmark enabled history")
	}
	oneOff, run := configuredApp(t, cfg, cfg.Connections[0].DSN())
	bookmarkKeys(oneOff, run)(controlKey('b'), "m")
	if oneOff.picker != nil || oneOff.dialog == nil || !strings.Contains(oneOff.dialog.lines[0], "saved profile") {
		t.Fatal("one-off target acquired a profile")
	}
	other := filepath.Join(t.TempDir(), "other.db")
	if err := os.WriteFile(other, nil, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SESSION_FIXTURE", config.SQLiteDSN(other))
	changed, run := configuredApp(t, cfg, "")
	bookmarkKeys(changed, run)(controlKey('b'), "m")
	if changed.picker == nil || len(changed.matches()) != 0 {
		t.Fatal("changed target acquired old bookmarks")
	}
	demo, run := connectedApp(t, db.DemoDSN)
	bookmarkKeys(demo, run)(controlKey('b'), "m")
	if demo.picker == nil || len(demo.matches()) != 0 {
		t.Fatal("demo leaked a saved profile")
	}
}

func TestBookmarkMarkerScope(t *testing.T) {
	sessionFixture(t)
	m, drive := demoApp(t)
	key := bookmarkKeys(m, drive)
	previous := m.queryeditor.Results()
	key(":", controlKey('r'), "SELECT {{id:int}}, {{id:bool}}", tea.KeyF5)
	if m.dialog == nil || m.dialog.title != "Invalid template" || m.queryeditor.Results() != previous || m.cancelQuery != nil {
		t.Fatal("invalid template reached the driver")
	}
	key(tea.KeyEscape, controlKey('r'), controlKey('y'), "SELECT '{{id:int}}' /* {{id:date}} */", tea.KeyF5)
	if data := m.queryeditor.Results(); m.dialog != nil || data == nil || data.Rows[0][0] != "{{id:int}}" {
		t.Fatal("quoted markers changed editor behavior")
	}
}

func TestBookmarkUnparameterizedReview(t *testing.T) {
	cfg, _ := sessionFixture(t)
	cfg.Session = config.Session{}
	t.Setenv("SESSION_FIXTURE", db.DemoDSN)
	m, drive := configuredApp(t, cfg, "")
	key := bookmarkKeys(m, drive)
	key(controlKey('k'), "save query bookmark", tea.KeyEnter, "Sample", tea.KeyEnter, tea.KeyEnter, tea.KeyEnter, controlKey('y'))
	key(":", controlKey('r'), "SELECT 0", controlKey('b'), "m", tea.KeyEnter, tea.KeyF5)
	if m.dialog == nil || m.dialog.sql != db.DemoQuery || m.dialog.bookmark.stage != bookmarkRun || m.cancelQuery != nil {
		t.Fatal("parameterless bookmark skipped confirmation")
	}
	key(controlKey('y'))
	if m.queryeditor.SQL() != "SELECT 0" || m.queryeditor.ResultSQL() != db.DemoQuery {
		t.Fatal("running from review changed the draft")
	}
	demo, run := demoApp(t)
	bookmarkKeys(demo, run)(controlKey('b'), "m")
	if demo.picker == nil || len(demo.matches()) != 0 {
		t.Fatal("named demo bookmark leaked to --demo")
	}
}
