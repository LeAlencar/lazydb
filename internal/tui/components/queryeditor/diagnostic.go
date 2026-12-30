package queryeditor

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/lealencar/lazydb/internal/errcode"
	"github.com/lealencar/lazydb/internal/render"
)

// These two local failures already have fixed messages. Never display the
// text of an arbitrary driver error, even if the driver type is unknown.
var (
	ErrNotConnected = errors.New("Not connected. Press F12 to reconnect.")
	ErrReadOnly     = errors.New("Read-only query failed. Check the statement, types and permissions.")
)

type queryOrigin struct {
	draft        string
	span         sqlRange
	line, column int
}

func (m *Model) queryError(msg QueryErrMsg) string {
	switch {
	case errors.Is(msg.Err, context.Canceled):
		return "Query cancelled"
	case errors.Is(msg.Err, context.DeadlineExceeded):
		return "Error: query deadline exceeded"
	case errors.Is(msg.Err, io.ErrUnexpectedEOF):
		return "Error: unexpected EOF. Check the connection and verify the outcome."
	case msg.Err == ErrNotConnected, msg.Err == ErrReadOnly:
		return "Error: " + msg.Err.Error()
	}
	d := errcode.Diagnose(msg.Err, msg.Query)
	title := d.Message
	if d.Position > 0 {
		line, column, mapped := m.locateError(msg.Query, d)
		label := "line"
		if !mapped {
			label = "statement line"
		}
		title = fmt.Sprintf("%s %d, column %d · %s", label, line, column, title)
	}
	return "Error: " + title + "\nHint: " + d.Hint
}

func (m *Model) clearDiagnostic() {
	m.err, m.origin, m.marker = "", nil, render.SQLMarker{}
}

func (m Model) CanJumpToError() bool {
	return m.marker.Line > 0 && !m.browsing && m.cursors == nil
}

// With a selection, scroll to the marker without changing either endpoint.
// The next navigation key resumes following the original caret.
func (m *Model) JumpToError() {
	if !m.CanJumpToError() || !m.focused {
		return
	}
	m.DismissCompletion()
	m.notice = ""
	if m.HasSelection() {
		m.marker.Reveal = true
		return
	}
	m.scopes = nil
	m.setCursor(m.marker.Line-1, m.marker.Column-1)
}

// Use the exact range captured before submission, including any leading
// whitespace trimmed by F5/F6. Never search the draft to assign a position.
func (m *Model) locateError(query string, d errcode.Diagnostic) (int, int, bool) {
	origin := m.origin
	if origin == nil || origin.draft != m.SQL() || origin.draft[origin.span.lo:origin.span.hi] != query {
		return d.Line, d.Column, false
	}
	rows, cols := lineColumn(origin.draft[:origin.span.lo])
	line, column := rows+d.Line, d.Column
	if d.Line == 1 {
		column += cols
	}
	m.marker = render.SQLMarker{Line: line, Column: column, Message: d.Message}
	// Keep the existing conservative automatic movement policy. Repeated
	// statements now get a marker and an explicit jump as well.
	if m.focused && !m.browsing && m.menu == nil && m.cursors == nil && !m.HasSelection() &&
		m.textarea.Line() == origin.line && m.textarea.Column() == origin.column &&
		strings.Index(origin.draft, query) == strings.LastIndex(origin.draft, query) {
		m.setCursor(line-1, column-1)
	}
	return line, column, true
}
