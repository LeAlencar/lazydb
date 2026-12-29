package tui

import (
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestSQLCursorBufferAndTabIsolation(t *testing.T) {
	m, drive := demoApp(t)
	m.relatedPreview = false
	key := bookmarkKeys(m, drive)
	next := tea.KeyPressMsg{Code: 'n', Mod: tea.ModAlt}
	prefix := controlKey('b')
	first := m.sqlBuffer
	const sql = "SELECT id, id"
	m.queryeditor.SetQuery(sql)
	key(":", next, "key", prefix, "a", sql, next)
	second := m.sqlBuffer
	if first == second || !first.queryeditor.MultiCursor() || !second.queryeditor.MultiCursor() {
		t.Fatal("switching buffers dropped the original cursor set")
	}
	key(prefix, "c")
	if m.sqlBuffer == second || m.queryeditor.MultiCursor() || m.queryeditor.CanUndoCursors() {
		t.Fatal("new tab inherited cursors or undo")
	}
	m.queryeditor.SetQuery("other")
	key(prefix, "p", "name", controlKey('k'), "clear secondary cursors", tea.KeyEnter, "!")
	if m.sqlBuffer != second || m.queryeditor.MultiCursor() || m.queryeditor.SQL() != "SELECT name, name!" {
		t.Fatal("palette did not keep just the primary caret", m.queryeditor.SQL())
	}
	key(prefix, "[", "_id")
	if m.sqlBuffer != first || m.queryeditor.SQL() != "SELECT key_id, key_id" {
		t.Fatal("resuming the first edit lost a caret")
	}
	key(controlKey('z'))
	if m.queryeditor.SQL() != sql || second.queryeditor.SQL() != "SELECT name, name!" || m.tabs[1].queryeditor.SQL() != "other" {
		t.Fatal("undo crossed buffers or tabs")
	}
}
