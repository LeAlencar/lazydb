package queryeditor

import (
	"strings"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
)

// A buffer keeps one undo slot. Formatting and a sequence of simultaneous
// edits both restore the original raw text and the direction of the selection.
type draftEdit struct {
	before, after string
	caret, lo, hi int
	multiple      bool
}

func (m Model) snapshotEdit(sql string) draftEdit {
	caret := m.caretByte(sql)
	lo, hi := caret, caret
	if a, b, ok := m.textarea.Selection(); ok {
		lo, hi = positionByte(sql, a.Row, a.Col), positionByte(sql, b.Row, b.Col)
	}
	return draftEdit{before: sql, caret: caret, lo: lo, hi: hi}
}

func (m *Model) undoEdit() {
	if m.cursors != nil && m.cursors.selecting() {
		m.ClearCursors()
		return
	}
	if e := m.undo; e != nil && (e.multiple || m.CanUndoFormat()) {
		if m.replaceSelection(e.before, e.caret, e.lo, e.hi) {
			m.undo, m.cursors = nil, nil
		}
	}
}

func lineColumn(prefix string) (int, int) {
	return strings.Count(prefix, "\n"), utf8.RuneCountInString(prefix[strings.LastIndexByte(prefix, '\n')+1:])
}

func (m *Model) replaceSelection(sql string, caret, lo, hi int) bool {
	if lo == hi {
		return m.setExactText(sql, caret)
	}
	next := *m
	if !next.setExactText(sql, len(sql)) {
		return false
	}
	move := func(offset int) {
		next.setCursor(lineColumn(sql[:offset]))
	}
	// Bubbles exposes keyboard selection but no logical range setter.
	// Set the anchor, jump to the head, then step away and back to
	// extend it without replaying every grapheme of a long selection.
	anchor, head := lo, hi
	forward, backward := tea.KeyRight, tea.KeyLeft
	if caret == lo {
		anchor, head = hi, lo
		forward, backward = backward, forward
	}
	shift := func(key rune) {
		next.textarea, _ = next.textarea.Update(tea.KeyPressMsg{Code: key, Mod: tea.ModShift})
	}
	move(anchor)
	shift(forward)
	move(head)
	shift(backward)
	shift(forward)
	if next.textarea.SelectedText() != sql[lo:hi] {
		return false
	}
	move(caret)
	m.textarea = next.textarea
	return true
}
