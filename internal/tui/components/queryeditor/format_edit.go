package queryeditor

import "errors"

// FormatEdit holds the exact source and replacement, independent of the
// wrapped preview. Only the editor can create or apply a replacement.
type FormatEdit struct {
	before, after string
	line, column  int
}

func (e *FormatEdit) SQL() string { return e.after }

func (m Model) CanFormat() bool { return !m.loading && !m.browsing }

func (m *Model) PreviewFormat(driver string) (*FormatEdit, error) {
	m.DismissCompletion()
	if !m.CanFormat() {
		return nil, errors.New("Return to an idle SQL editor before formatting.")
	}
	if m.textarea.HasSelection() {
		return nil, errors.New("Clear the selection to format the whole draft.")
	}
	before := m.SQL()
	after, err := formatSQL(before, driver)
	if err != nil {
		return nil, err
	}
	if after == before {
		return nil, errors.New("The draft is already formatted.")
	}
	return &FormatEdit{before, after, m.textarea.Line(), m.textarea.Column()}, nil
}

func (m *Model) ApplyFormat(edit *FormatEdit) error {
	if !m.CanFormat() || m.SQL() != edit.before {
		return errors.New("The editor changed. Preview the draft again.")
	}
	// SetValue can silently limit the number of lines. Resetting a copy
	// creates a new buffer, so a truncated replacement never reaches SQL().
	next := m.textarea
	next.SetValue(edit.after)
	if next.Value() != edit.after {
		return errors.New("The formatted draft exceeds the editor limits.")
	}
	m.textarea, m.undoFormat = next, edit
	m.notice = ""
	return nil
}

func (m Model) CanUndoFormat() bool { return m.undoFormat != nil && m.CanFormat() }

func (m *Model) restoreFormat() {
	if m.CanUndoFormat() {
		edit := m.undoFormat
		m.undoFormat = nil
		m.textarea.SetValue(edit.before)
		m.setCursor(edit.line, edit.column)
	}
}
