package queryeditor

import (
	"errors"
	"strings"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
)

// The edit and cursor offsets are in bytes of the original draft. The
// wrapped, terminal-safe review never becomes editor content.
type FormatEdit struct {
	before, after string
	start, end    int
	caret, mapped int
	lo, hi        int
}

func (e *FormatEdit) SQL() string { return e.after }

func (e *FormatEdit) Review() (before, after string) {
	return e.before[e.start:e.end], e.after[e.start : e.end+len(e.after)-len(e.before)]
}

func (m Model) CanFormat() bool { return !m.loading && !m.browsing }

func (m *Model) PreviewFormat(driver string) (*FormatEdit, error) {
	m.DismissCompletion()
	if !m.CanFormat() {
		return nil, errors.New("Return to an idle SQL editor before formatting.")
	}
	before := m.SQL()
	caret := m.caretByte(before)
	lo, hi := caret, caret
	if a, b, ok := m.textarea.Selection(); ok {
		lo, hi = positionByte(before, a.Row, a.Col), positionByte(before, b.Row, b.Col)
	}
	start, end, err := formatScope(before, driver, lo, hi)
	if err != nil {
		return nil, err
	}
	replacement, mapped, err := formatRange(before, driver, start, end, caret)
	if err != nil {
		return nil, err
	}
	if replacement == before[start:end] {
		return nil, errors.New("The statement is already formatted.")
	}
	return &FormatEdit{
		before: before, after: before[:start] + replacement + before[end:],
		start: start, end: end, caret: caret, mapped: mapped, lo: lo, hi: hi,
	}, nil
}

func (m *Model) ApplyFormat(edit *FormatEdit) error {
	if !m.CanFormat() || m.SQL() != edit.before {
		return errors.New("The editor changed. Preview the draft again.")
	}
	hi := edit.hi
	if edit.lo != hi {
		hi += len(edit.after) - len(edit.before)
	}
	if !m.replaceFormat(edit.after, edit.mapped, edit.lo, hi) {
		return errors.New("The formatted draft exceeds the editor limits.")
	}
	m.undoFormat = edit
	m.notice = ""
	return nil
}

func (m Model) CanUndoFormat() bool { return m.undoFormat != nil && m.CanFormat() }

func (m *Model) restoreFormat() {
	if m.CanUndoFormat() {
		edit := m.undoFormat
		if m.replaceFormat(edit.before, edit.caret, edit.lo, edit.hi) {
			m.undoFormat = nil
		}
	}
}

func (m *Model) replaceFormat(sql string, caret, lo, hi int) bool {
	next := *m
	if !next.setExactText(sql) {
		return false
	}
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
