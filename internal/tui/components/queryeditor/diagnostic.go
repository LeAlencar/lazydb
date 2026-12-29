package queryeditor

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/lealencar/lazydb/internal/errcode"
)

// These two local failures already have fixed messages. Never display the
// text of an arbitrary driver error, even if the driver type is unknown.
var (
	ErrNotConnected = errors.New("Not connected. Press F12 to reconnect.")
	ErrReadOnly     = errors.New("Read-only query failed. Check the statement, types and permissions.")
)

type queryOrigin struct {
	draft        string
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

// F5 trims whitespace and F6 can submit a substring. Map a unique match
// back to the original draft. Never guess between identical statements or
// move a selection or a cursor that the user has since moved.
func (m *Model) locateError(query string, d errcode.Diagnostic) (int, int, bool) {
	origin := m.origin
	if origin == nil || origin.draft != m.SQL() {
		return d.Line, d.Column, false
	}
	start := strings.Index(origin.draft, query)
	if start < 0 || start != strings.LastIndex(origin.draft, query) {
		return d.Line, d.Column, false
	}
	prefix := origin.draft[:start]
	line, column := d.Line+strings.Count(prefix, "\n"), d.Column
	if d.Line == 1 {
		column += utf8.RuneCountInString(prefix[strings.LastIndexByte(prefix, '\n')+1:])
	}
	if m.focused && !m.browsing && m.menu == nil && m.cursors == nil && !m.textarea.HasSelection() &&
		m.textarea.Line() == origin.line && m.textarea.Column() == origin.column {
		m.setCursor(line-1, column-1)
	}
	return line, column, true
}
