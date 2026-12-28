package tui

import (
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
)

func TestSQLBufferSelectionUndoAndResultHistory(t *testing.T) {
	m, drive := demoApp(t)
	key := bookmarkKeys(m, drive)
	origin, pool := m.sqlBuffer, m.pool
	const selection = "SELECT '東京' AS city"
	const other = "select 1,2 from customers"
	draft := strings.Repeat("-- São Paulo\n", 36) + selection
	m.queryeditor.SetQuery(draft)
	key(":")
	for range []rune(selection) {
		key(tea.KeyPressMsg{Code: tea.KeyLeft, Mod: tea.ModShift})
	}
	before := checkFrame(t, m, 80, 24)
	key(controlKey('b'), "a", other, tea.KeyF10, tea.KeyEnter)
	second := m.sqlBuffer
	if !m.queryeditor.CanUndoFormat() || m.queryeditor.Results() != nil || second == origin || m.pool != pool || len(m.tabs) != 1 {
		t.Fatal("missing independent SQL editor on original connection")
	}
	key(controlKey('b'), "[")
	if after := checkFrame(t, m, 80, 24); before != after || !strings.Contains(after, "F6 selection") || m.sqlBuffer != origin {
		t.Fatalf("selection, scroll or focus changed\n%s\n%s", before, after)
	}
	key(tea.KeyF6)
	if m.queryeditor.ResultSQL() != selection || m.queryeditor.SQL() != draft || !m.queryeditor.CanSwitchResults() {
		t.Fatal("F6 did not use the original buffer selection and history")
	}
	key(controlKey('b'), "e", "draft 2", tea.KeyEnter, controlKey('z'))
	if m.sqlBuffer != second || m.queryeditor.SQL() != other || m.queryeditor.CanSwitchResults() {
		t.Fatal("format undo or result history crossed buffers")
	}
	key(tea.KeyLeft, controlKey('b'), "[", controlKey('b'), "]", "!")
	if m.queryeditor.SQL() != other[:len(other)-1]+"!s" {
		t.Fatal("cursor moved on buffer switch")
	}
	key(tea.KeyF12)
	if m.sqlBuffer != second || origin.queryeditor.Results() != nil || !origin.dirty() || origin.queryeditor.SQL() != draft || !second.dirty() {
		t.Fatal("reconnection lost drafts or retained stale results")
	}
	key(controlKey('b'), "[", tea.KeyF6)
	if m.queryeditor.ResultSQL() != selection {
		t.Fatal("reconnection lost the selection in a background buffer")
	}
}

func TestSQLBufferDelayedRunsAndCancellation(t *testing.T) {
	m, drive := demoApp(t)
	key := bookmarkKeys(m, drive)
	m.relatedPreview = false
	key(":")
	first, tab := m.sqlBuffer, m.workspace
	first.queryeditor.SetQuery("SELECT 'one'")
	submitOne := step(m, tea.KeyPressMsg{Code: tea.KeyF5})
	key(controlKey('b'), "a", "SELECT 'two'")
	second := m.sqlBuffer
	submitTwo := step(m, tea.KeyPressMsg{Code: tea.KeyF5})
	runOne := step(m, submitOne())().(tea.BatchMsg)[0]
	runTwo := step(m, submitTwo())().(tea.BatchMsg)[0]
	nextOne := step(m, runOne())
	if nextOne == nil || first.cancelQuery == nil || second.cancelQuery == nil || second.queryeditor.Results() != nil {
		t.Fatal("submissions or first partial batch crossed buffers")
	}
	late := nextOne()
	nextTwo := step(m, runTwo())
	key(controlKey('b'), "[", " -- edited", controlKey('x'))
	if first.cancelQuery != nil || second.cancelQuery == nil || m.running&sqlWork == 0 || !strings.Contains(ansi.Strip(first.queryeditor.View()), "Query cancelled") {
		t.Fatal("cancellation affected another buffer")
	}
	if step(m, late) != nil || first.queryeditor.Results() != nil {
		t.Fatal("late completion revived a cancelled query")
	}
	m.addWorkspace("other")
	m.queryeditor.SetQuery("untouched")
	drive(nextTwo)
	if tab.running&sqlWork != 0 || !tab.unread || m.queryeditor.SQL() != "untouched" || m.queryeditor.Results() != nil ||
		second.queryeditor.Results() == nil || second.queryeditor.Results().Rows[0][0] != "two" || second.queryeditor.ResultSQL() != "SELECT 'two'" {
		t.Fatal("result changed profile, tab or buffer")
	}
	m.activate(0)
	if m.sqlBuffer != first || first.queryeditor.SQL() != "SELECT 'one' -- edited" {
		t.Fatal("background reply stole the active draft")
	}
	submit := step(m, tea.KeyPressMsg{Code: tea.KeyF5})
	key(controlKey('b'), "d", controlKey('y'))
	if step(m, submit()) != nil || m.sqlBuffer != second || second.cancelQuery != nil {
		t.Fatal("closed buffer submitted SQL to its replacement")
	}
}

func TestSQLBufferDeferredProductionReview(t *testing.T) {
	m, drive := demoApp(t)
	key := bookmarkKeys(m, drive)
	m.production = true
	key(":", controlKey('r'), "SELECT 'reviewed'")
	first := m.sqlBuffer
	submit := step(m, tea.KeyPressMsg{Code: tea.KeyF5})
	key(controlKey('b'), "a", "SELECT 'other'")
	drive(submit)
	if m.dialog != nil || first.cancelQuery != nil || first.review == "" {
		t.Fatal("production prompt appeared in another buffer")
	}
	key(controlKey('b'), "[")
	if m.dialog == nil || m.dialog.sql != "SELECT 'reviewed'" || m.dialog.mode != runDialog || first.cancelQuery != nil {
		t.Fatal("missing original production confirmation")
	}
	key(tea.KeyEscape)
	if first.queryeditor.Running() || first.review != "" {
		t.Fatal("cancel did not clear review")
	}
	key(tea.KeyF5, controlKey('y'))
	if m.queryeditor.ResultSQL() != "SELECT 'reviewed'" {
		t.Fatal("confirmed statement ran in wrong editor")
	}
}

func TestSQLBufferDiscardAndQuit(t *testing.T) {
	m, drive := demoApp(t)
	key := bookmarkKeys(m, drive)
	key(controlKey('b'), "a", "unsaved", controlKey('r'))
	if m.dialog == nil || m.dialog.mode != clearBufferDialog {
		t.Fatal("cleared unsaved draft without confirmation")
	}
	key(tea.KeyEscape, controlKey('b'), "d", tea.KeyEnter, tea.PasteMsg{Content: "ctrl+y"})
	if m.dialog == nil || m.dialog.mode != closeBufferDialog || len(m.buffers) != 2 {
		t.Fatal("closed dirty draft without confirmation")
	}
	key(tea.KeyEscape, controlKey('b'), "c")
	if step(m, controlKey('c')) != nil || m.quitPrompt == nil {
		t.Fatal("quit ignored dirty background tab")
	}
	if frame := checkFrame(t, m, 32, 12); !strings.Contains(frame, "ctrl+y quit") || !strings.Contains(frame, "Tab 1") {
		t.Fatal(frame)
	}
	key(tea.KeyEscape, "q")
	if m.quitPrompt == nil {
		t.Fatal("q bypassed confirmation")
	}
	key(tea.KeyEscape, controlKey('b'), "p")
	if m.queryeditor.SQL() != "unsaved" || m.activePanel != panelQuery {
		t.Fatal("cancelling close lost the editor")
	}
	key(controlKey('b'), "d", controlKey('y'))
	if len(m.buffers) != 1 || m.dirty() || m.queryeditor.SQL() != db.DemoQuery {
		t.Fatal("discard changed another buffer")
	}
	key(controlKey('b'), "d")
	if len(m.buffers) != 1 || m.queryeditor.SQL() != "" || m.pool == nil {
		t.Fatal("closing last buffer lost the connection")
	}
}

func TestSQLBufferExternalEditorOwnership(t *testing.T) {
	m, drive := demoApp(t)
	key := bookmarkKeys(m, drive)
	t.Setenv("VISUAL", fakeEditorCommand(t, "save"))
	path := filepath.Join(t.TempDir(), "draft.sql")
	writeFixtureSQL(t, path, editorDraft)
	key(controlKey('b'), "o", tea.PasteMsg{Content: path}, tea.KeyEnter)
	original := m.sqlBuffer
	step(m, controlKey('g'))
	e := m.editor
	key(controlKey('b'), "a", tea.PasteMsg{Content: editorDraft})
	step(m, editorDone{e, e.Run()})
	if original.dirty() || m.queryeditor.SQL() != editorDraft {
		t.Fatal("late external reply changed an equal draft")
	}
	key(controlKey('b'), "[")
	step(m, controlKey('g'))
	e = m.editor
	step(m, editorDone{e, e.Run()})
	if m.sqlBuffer != original || !m.dirty() || m.queryeditor.SQL() != editedDraft || m.path != path || m.queryeditor.Results() != nil {
		t.Fatal("external edit changed file ownership or executed SQL")
	}
	checkFixtureSQL(t, path, editorDraft)
	if tab := m.snapshot(config.Session{}); tab.Draft != "" {
		t.Fatal("unsaved draft included in default snapshot")
	}
	if tab := m.snapshot(config.Session{Drafts: true}); tab.Draft != editedDraft {
		t.Fatal("opt-in snapshot missed active editor")
	}
	key(controlKey('s'))
	checkFixtureSQL(t, path, editedDraft)
}

func TestSQLBufferCloseWhileSubmitting(t *testing.T) {
	m, drive := demoApp(t)
	key := bookmarkKeys(m, drive)
	key(controlKey('b'), "a", "SELECT 'pending'")
	b := m.sqlBuffer
	submit := step(m, tea.KeyPressMsg{Code: tea.KeyF5})
	key(controlKey('b'), "d")
	run := step(m, submit())
	key(controlKey('y'))
	if m.sqlBuffer != b || b.cancelQuery == nil || m.dialog == nil || m.dialog.title != "SQL running" {
		t.Fatal("close detached a running query")
	}
	key(tea.KeyEscape, controlKey('b'), "[", tea.KeyF12)
	if m.dialog == nil || m.dialog.title != "SQL running" || b.cancelQuery == nil {
		t.Fatal("reconnect interrupted a background query")
	}
	key(tea.KeyEscape, controlKey('b'), "]", controlKey('x'))
	drive(run)
	if b.cancelQuery != nil || b.queryeditor.Results() != nil {
		t.Fatal("cancelled query ran after close was refused")
	}
}
