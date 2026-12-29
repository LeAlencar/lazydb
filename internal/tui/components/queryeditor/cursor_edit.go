package queryeditor

import (
	"strings"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"github.com/atotto/clipboard"
	"github.com/lealencar/lazydb/internal/render"
)

type cursorPaste struct {
	owner *cursorSet
	text  string
	err   error
}

func (m Model) CanUndoCursors() bool {
	return m.undo != nil && m.undo.multiple && (m.cursors == nil || !m.cursors.selecting())
}

// The textarea owns ordinary movement and shifted selection. Return to the
// primary cursor first. Never let an unhandled edit change just one range.
func (m *Model) cursorInput(msg tea.KeyPressMsg) tea.Cmd {
	k := m.textarea.KeyMap
	switch {
	case msg.String() == "esc":
		m.ClearCursors()
	case key.Matches(msg, k.CharacterForward, k.CharacterBackward, k.WordForward, k.WordBackward,
		k.LineNext, k.LinePrevious, k.LineStart, k.LineEnd, k.PageUp, k.PageDown, k.InputBegin, k.InputEnd,
		k.SelectCharacterForward, k.SelectCharacterBackward, k.SelectWordForward, k.SelectWordBackward,
		k.SelectLineUp, k.SelectLineDown):
		m.ClearCursors()
		var cmd tea.Cmd
		m.textarea, cmd = m.textarea.Update(msg)
		return cmd
	case key.Matches(msg, k.DeleteCharacterBackward):
		m.editCursors("", -1)
	case key.Matches(msg, k.DeleteCharacterForward):
		m.editCursors("", 1)
	case key.Matches(msg, k.InsertNewline):
		m.editCursors("\n", 0)
	case key.Matches(msg, k.Paste):
		owner := m.cursors
		return func() tea.Msg {
			text, err := clipboard.ReadAll()
			return cursorPaste{owner, text, err}
		}
	case msg.Text != "" && msg.Mod&(tea.ModCtrl|tea.ModAlt) == 0:
		m.editCursors(msg.Text, 0)
	default:
		m.notice = "Press Esc to return to one cursor first."
	}
	return nil
}

// Apply one change in original byte order. A deletion extends an empty
// range by one grapheme, without consuming a second cursor's text.
func (m *Model) editCursors(text string, direction int) {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	if text == "" && direction == 0 {
		return
	}
	c, sql := m.cursors, m.SQL()
	// Check the multiplied paste size before building a replacement.
	const limit = 1 << 20
	if len(text) > limit/len(c.ranges) {
		m.notice = "Multi-cursor edits must fit in 1 MiB."
		return
	}
	after, next := c.replace(sql, text, direction)
	if len(after) > limit {
		m.notice = "Multi-cursor edits must fit in 1 MiB."
		return
	}

	var edit draftEdit
	if c.selecting() {
		edit = m.snapshotEdit(sql)
		edit.multiple = true
	} else {
		edit = *m.undo
	}
	at := next.ranges[next.primary].Start
	if !m.setExactText(after, at) {
		m.notice = "Use UTF-8, spaces instead of tabs and at most 10,000 lines."
		return
	}
	edit.after = after
	m.undo, m.cursors, m.notice = &edit, next, ""
	if len(next.ranges) == 1 {
		m.ClearCursors()
	}
}

func (c *cursorSet) replace(sql, text string, direction int) (string, *cursorSet) {
	var boundary []bool
	if direction != 0 && !c.selecting() {
		boundary = clusterBoundaries(sql)
	}
	var out strings.Builder
	positions := make([]int, len(c.ranges))
	from := 0
	for i, r := range c.ranges {
		if boundary != nil {
			if direction < 0 && r.Start > 0 {
				r.Start--
				for !boundary[r.Start] {
					r.Start--
				}
			}
			if direction > 0 && r.End < len(sql) {
				r.End++
				for !boundary[r.End] {
					r.End++
				}
			}
		}
		out.WriteString(sql[from:r.Start])
		out.WriteString(text)
		positions[i] = out.Len()
		from = r.End
	}
	out.WriteString(sql[from:])
	after := out.String()
	// Joined text may form a new cluster. Snap forward and coalesce any
	// coincident cursors, e.g. after removing adjacent selected ranges.
	boundary = clusterBoundaries(after)
	next := &cursorSet{ranges: make([]render.SQLRange, 0, len(positions))}
	for i, at := range positions {
		for !boundary[at] {
			at++
		}
		if n := len(next.ranges); n == 0 || next.ranges[n-1].Start != at {
			next.ranges = append(next.ranges, render.SQLRange{Start: at, End: at})
		}
		if i == c.primary {
			next.primary = len(next.ranges) - 1
		}
	}
	return after, next
}
