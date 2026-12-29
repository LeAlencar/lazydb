package queryeditor

import "errors"

// The edit and cursor offsets are in bytes of the original draft. The
// wrapped, terminal-safe review never becomes editor content.
type FormatEdit struct {
	draftEdit
	start, end, mapped int
}

func (e *FormatEdit) SQL() string { return e.after }

func (e *FormatEdit) Review() (before, after string) {
	return e.before[e.start:e.end], e.after[e.start : e.end+len(e.after)-len(e.before)]
}

func (m Model) CanFormat() bool { return !m.loading && !m.browsing && m.cursors == nil }

func (m *Model) PreviewFormat(driver string) (*FormatEdit, error) {
	m.DismissCompletion()
	if !m.CanFormat() {
		return nil, errors.New("Return to an idle SQL editor before formatting.")
	}
	before := m.SQL()
	edit := m.snapshotEdit(before)
	start, end, err := formatScope(before, driver, edit.lo, edit.hi)
	if err != nil {
		return nil, err
	}
	replacement, mapped, err := formatRange(before, driver, start, end, edit.caret)
	if err != nil {
		return nil, err
	}
	if replacement == before[start:end] {
		return nil, errors.New("The statement is already formatted.")
	}
	edit.after = before[:start] + replacement + before[end:]
	return &FormatEdit{draftEdit: edit, start: start, end: end, mapped: mapped}, nil
}

func (m *Model) ApplyFormat(edit *FormatEdit) error {
	if !m.CanFormat() || m.SQL() != edit.before {
		return errors.New("The editor changed. Preview the draft again.")
	}
	hi := edit.hi
	if edit.lo != hi {
		hi += len(edit.after) - len(edit.before)
	}
	if !m.replaceSelection(edit.after, edit.mapped, edit.lo, hi) {
		return errors.New("The formatted draft exceeds the editor limits.")
	}
	m.undo = &edit.draftEdit
	m.notice = ""
	return nil
}

func (m Model) CanUndoFormat() bool { return m.undo != nil && !m.undo.multiple && m.CanFormat() }
