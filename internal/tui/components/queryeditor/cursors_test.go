package queryeditor

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func cursorKeys(m *Model, keys ...tea.Msg) {
	for _, msg := range keys {
		if code, ok := msg.(rune); ok {
			msg = tea.KeyPressMsg{Code: code}
		}
		*m, _ = m.Update(msg)
	}
}

func TestCursorOccurrencesWrapAndUndoTogether(t *testing.T) {
	m := setupModel()
	const sql = "SELECT id, order_id, id2, ID, id FROM items\nWHERE id = 1"
	m.SetQuery(sql)
	m.setCursor(0, len("SELECT id, order_id, id2, ID, i"))
	altN := tea.KeyPressMsg{Code: 'n', Mod: tea.ModAlt}
	cursorKeys(&m, altN, altN, altN)
	if !m.MultiCursor() || len(m.cursors.ranges) != 3 || m.cursors.primary != 1 || m.notice == "" {
		t.Fatalf("unexpected wrapped matches: %+v, %q", m.cursors, m.notice)
	}
	if m.Run() != nil || m.RunStatement("sqlite") != nil || m.CanFormat() || m.loading || len(m.history) != 0 {
		t.Fatal("multi-cursor selection allowed submission or formatting")
	}
	cursorKeys(&m, keyPress('k'), keyPress('e'), keyPress('y'), tea.KeyEnter, tea.KeyBackspace)
	if m.SQL() != "SELECT key, order_id, id2, ID, key FROM items\nWHERE key = 1" || !m.CanUndoCursors() {
		t.Fatalf("unexpected replacement: %q", m.SQL())
	}
	cursorKeys(&m, tea.KeyEscape)
	if m.MultiCursor() || !m.focused || m.textarea.Column() != len("SELECT key, order_id, id2, ID, key") {
		t.Fatal("Esc lost the primary caret")
	}
	cursorKeys(&m, ctrlKeyPress("ctrl+z"))
	if m.SQL() != sql || m.textarea.Column() != len("SELECT id, order_id, id2, ID, i") || m.CanUndoCursors() {
		t.Fatal("undo did not restore the original name and caret")
	}
	cursorKeys(&m, altN, tea.KeyEscape, keyPress('!'))
	if m.SQL() != "SELECT id, order_id, id2, ID, i!d FROM items\nWHERE id = 1" {
		t.Fatalf("single-cursor typing after Esc: %q", m.SQL())
	}
}

func TestCursorMultilineSelectionAndPaste(t *testing.T) {
	m := setupModel()
	const part = "東京\ne\u0301👩‍💻"
	const sql = part + " | " + part
	m.SetQuery(sql)
	for range 5 {
		cursorKeys(&m, tea.KeyPressMsg{Code: tea.KeyLeft, Mod: tea.ModShift})
	}
	if m.textarea.SelectedText() != part {
		t.Fatal(m.textarea.SelectedText())
	}
	caret := m.caretByte(sql)
	m.SelectNextOccurrence()
	cursorKeys(&m, tea.PasteMsg{Content: "名\r\n👩‍💻e\u0301"}, tea.KeyBackspace)
	if m.SQL() != "名\n👩‍💻 | 名\n👩‍💻" {
		t.Fatal(m.SQL())
	}
	cursorKeys(&m, tea.KeyBackspace, keyPress('!'))
	if m.SQL() != "名\n! | 名\n!" {
		t.Fatal(m.SQL())
	}
	cursorKeys(&m, ctrlKeyPress("ctrl+z"))
	if m.MultiCursor() || m.SQL() != sql || m.caretByte(sql) != caret || m.textarea.SelectedText() != part {
		t.Fatal("undo failed to restore the backwards multiline selection")
	}
	m.SelectNextOccurrence()
	cursorKeys(&m, tea.KeyDelete, tea.KeyDelete)
	if m.SQL() != "| " {
		t.Fatalf("delete selection then next character at each caret: %q", m.SQL())
	}
}

func TestCursorBoundariesAndCollisions(t *testing.T) {
	m := setupModel()
	m.SetQuery("e e\u0301 e")
	m.setCursor(0, 0)
	cursorKeys(&m, tea.KeyPressMsg{Code: tea.KeyRight, Mod: tea.ModShift})
	m.SelectNextOccurrence()
	cursorKeys(&m, keyPress('ø'))
	if m.SQL() != "ø e\u0301 ø" {
		t.Fatal("selected the base of a combining sequence", m.SQL())
	}
	m.SetQuery("👩 👩‍💻 👩")
	m.setCursor(0, 0)
	cursorKeys(&m, tea.KeyPressMsg{Code: tea.KeyRight, Mod: tea.ModShift})
	m.SelectNextOccurrence()
	cursorKeys(&m, tea.KeyBackspace, tea.KeyDelete, tea.KeyDelete)
	if m.SQL() != " " {
		t.Fatal("matched or deleted part of a joined emoji", m.SQL())
	}
	m.SetQuery("aaaaa")
	m.setCursor(0, 1)
	for range 2 {
		cursorKeys(&m, tea.KeyPressMsg{Code: tea.KeyRight, Mod: tea.ModShift})
	}
	m.SelectNextOccurrence()
	m.SelectNextOccurrence()
	if !m.MultiCursor() || len(m.cursors.ranges) != 2 {
		t.Fatal("overlap or duplicate match")
	}
	cursorKeys(&m, tea.KeyDelete)
	if m.MultiCursor() || m.SQL() != "a" {
		t.Fatal("coincident cursors were not merged")
	}
	cursorKeys(&m, keyPress('x'), ctrlKeyPress("ctrl+z"))
	if m.SQL() != "ax" {
		t.Fatal("typed twice or restored stale undo")
	}
}

func TestCursorPasteOwnershipAndLimits(t *testing.T) {
	m := setupModel()
	const sql = "a a a"
	m.SetQuery(sql)
	owner, _, _ := m.BeginCompletion(t.Context())
	m.SelectNextOccurrence()
	if owner.Err() == nil || m.Completing() || !m.MultiCursor() {
		t.Fatal("starting selection did not dismiss pending completion")
	}
	original := m.cursors
	for _, text := range []string{"\x1b[2J", strings.Repeat("a", 1<<19+1), strings.Repeat("\n", 5000)} {
		cursorKeys(&m, tea.PasteMsg{Content: text})
		if m.notice == "" || m.cursors != original || m.SQL() != sql || m.undo != nil {
			t.Fatal("partial or sanitized edit")
		}
	}
	m.SelectNextOccurrence()
	cursorKeys(&m, cursorPaste{owner: original, text: "late"})
	if m.SQL() != sql {
		t.Fatal("stale clipboard response changed another selection")
	}
	cursorKeys(&m, cursorPaste{owner: m.cursors, text: "b"})
	if m.SQL() != "b b b" {
		t.Fatal("paste missed a caret", m.SQL())
	}
	m.SetQuery("different")
	cursorKeys(&m, ctrlKeyPress("ctrl+z"))
	if m.MultiCursor() || m.SQL() != "different" {
		t.Fatal("stale state survived draft replacement")
	}
}

func TestCursorScrollAndClick(t *testing.T) {
	m := setupModel()
	m.SetSize(32, 10)
	m.SetQuery("東京\n" + strings.Repeat("-- long comment that wraps onto a second line\n", 15) + "東京 END")
	m.setCursor(0, 0)
	m.SelectNextOccurrence()
	if _, start := m.sqlWindow(); start == 0 || !strings.Contains(ansi.Strip(m.View()), "2 cursors") {
		t.Fatal("the next match was not scrolled into view")
	}
	x, y := screenCell(t, m, "END")
	m.Click(x, y)
	cursorKeys(&m, keyPress('!'))
	if m.MultiCursor() || !strings.HasSuffix(m.SQL(), "東京 !END") || strings.Count(m.SQL(), "!") != 1 {
		t.Fatal("click missed the centered listing or kept editing both matches")
	}
}

func TestCursorSingleKeyBindingsAndFormatUndo(t *testing.T) {
	m := setupModel()
	m.SetQuery("unique")
	m.SelectNextOccurrence()
	if m.MultiCursor() || m.notice == "" || m.textarea.HasSelection() {
		t.Fatal("a failed search entered multi-cursor mode")
	}
	cursorKeys(&m, tea.KeyLeft, tea.KeyPressMsg{Code: 'd', Mod: tea.ModCtrl})
	if m.SQL() != "uniqu" {
		t.Fatal("ordinary Ctrl+D no longer deletes forward")
	}
	const sql = "select  id,id from t"
	m.SetQuery(sql)
	m.setCursor(0, len("select  i"))
	format, err := m.PreviewFormat("sqlite")
	if err != nil || m.ApplyFormat(format) != nil {
		t.Fatal("could not prepare format undo", err)
	}
	m.SelectNextOccurrence()
	cursorKeys(&m, tea.KeyEscape)
	if !m.CanUndoFormat() {
		t.Fatal("selection alone discarded format undo")
	}
	m.SelectNextOccurrence()
	m.InsertSQL("code")
	cursorKeys(&m, tea.KeyRight, ctrlKeyPress("ctrl+z"))
	if m.MultiCursor() || m.SQL() != format.SQL() || m.CanUndoFormat() {
		t.Fatal("cursor movement or undo used the wrong edit")
	}
}
