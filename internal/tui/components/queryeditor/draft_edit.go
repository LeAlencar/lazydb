package queryeditor

import (
	"strings"
	"unicode/utf8"
)

// A buffer keeps one undo slot. Formatting and a sequence of simultaneous
// edits both restore the original raw text and the direction of the selection.
type draftEdit struct {
	before, after string
	caret, lo, hi int
	multiple      bool
}

func (m Model) snapshotEdit(sql string) draftEdit {
	caret, lo, hi := m.selectionOffsets(sql)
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
	if !next.setExactText(sql, len(sql)) || !next.setSelection(sql, caret, lo, hi) {
		return false
	}
	m.clearDiagnostic()
	m.textarea = next.textarea
	m.scopes = nil
	return true
}
