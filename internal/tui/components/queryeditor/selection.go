package queryeditor

import (
	"strings"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
)

// The first entry is the user's exact selection (or just the caret).
// Each buffer owns its path, so switching panes never retargets a range.
type selectionPath struct {
	ranges   []sqlRange
	index    int
	backward bool
}

func (m *Model) ExpandSelection(driver string) {
	if !m.focused || m.browsing {
		return
	}
	m.DismissCompletion()
	sql := m.SQL()
	if m.scopes == nil {
		caret, lo, hi := m.selectionOffsets(sql)
		ranges := selectionRanges(sql, driver, sqlRange{lo, hi})
		if len(ranges) < 2 {
			return
		}
		m.scopes = &selectionPath{ranges: ranges, backward: caret == lo && lo != hi}
	}
	if m.scopes.index+1 < len(m.scopes.ranges) {
		m.selectScope(sql, m.scopes.index+1)
	}
}

func (m *Model) ShrinkSelection() {
	if !m.focused || m.browsing || m.scopes == nil {
		return
	}
	m.DismissCompletion()
	m.selectScope(m.SQL(), m.scopes.index-1)
}

func (m *Model) selectScope(sql string, index int) {
	r := m.scopes.ranges[index]
	caret := r.hi
	if m.scopes.backward {
		caret = r.lo
	}
	if !m.setSelection(sql, caret, r.lo, r.hi) || index == 0 {
		m.scopes = nil
		return
	}
	m.scopes.index = index
	m.notice = ""
}

func (m Model) selectionOffsets(sql string) (caret, lo, hi int) {
	caret = m.caretByte(sql)
	if a, b, ok := m.textarea.Selection(); ok {
		return caret, positionByte(sql, a.Row, a.Col), positionByte(sql, b.Row, b.Col)
	}
	return caret, caret, caret
}

func (m *Model) setSelection(sql string, caret, lo, hi int) bool {
	next := *m
	next.textarea.ClearSelection()
	move := func(offset int) {
		prefix := sql[:offset]
		next.setCursor(strings.Count(prefix, "\n"), utf8.RuneCountInString(prefix[strings.LastIndexByte(prefix, '\n')+1:]))
	}
	if lo != hi {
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
	}
	move(caret)
	m.textarea = next.textarea
	return true
}
