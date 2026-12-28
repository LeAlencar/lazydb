package tui

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"

	tea "charm.land/bubbletea/v2"

	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/tui/components/queryeditor"
)

// A buffer owns a complete editor, including its textarea, selection, format
// undo, history and grids. The workspace owns the pool and the catalog.
type sqlBuffer struct {
	queryeditor queryeditor.Model
	number      int
	path, clean string
	file        sqlFile
	cancelQuery context.CancelFunc
	demoResults bool
	review      string
}

func (b *sqlBuffer) dirty() bool {
	sql := b.queryeditor.SQL()
	return sql != b.clean && (b.path != "" || sql != "")
}

func (b *sqlBuffer) label() string {
	name := fmt.Sprintf("Draft %d", b.number)
	if b.path != "" {
		name = fmt.Sprintf("%d %s", b.number, render.Cell(filepath.Base(b.path)))
	}
	if b.dirty() {
		name = "*" + name
	}
	return name
}

func (w *workspace) addBuffer(sql string) *sqlBuffer {
	b := &sqlBuffer{queryeditor: queryeditor.New()}
	if sql != "" && !b.queryeditor.ReplaceDraft(sql) {
		return nil
	}
	w.bufferNumber++
	b.number = w.bufferNumber
	b.queryeditor.SetTarget(w.sqlTarget)
	w.buffers = append(w.buffers, b)
	return b
}

func (w *workspace) setSQLTarget(target string) {
	w.sqlTarget = target
	for _, b := range w.buffers {
		b.stopQuery()
		b.review, b.demoResults = "", false
		b.queryeditor.SetTarget(target)
	}
}

func (m *Model) selectBuffer(b *sqlBuffer) tea.Cmd {
	m.demoStartup = false
	m.queryeditor.SetFocused(false)
	if b == m.split.other {
		m.split.other = m.sqlBuffer
		m.split.activeRight = !m.split.activeRight
	}
	m.sqlBuffer = b
	cmd := m.move("j")
	switch {
	case b.cancelQuery != nil:
		m.statusbar.SetRunning("running · ctrl+x cancel")
	case m.hasRunningSQL():
		m.statusbar.SetStatus("SQL running · ctrl+b e")
	case b.queryeditor.Results() != nil:
		m.showResult()
	case m.pool != nil:
		m.statusbar.SetStatus("")
	}
	if b.review != "" {
		query := b.review
		b.review = ""
		return tea.Batch(cmd, m.reviewSQL(query))
	}
	return cmd
}

func (m *Model) listBuffers(split bool) {
	p := &switcher{title: "SQL buffers · " + m.bookmarkProfile(), row: slices.Index(m.buffers, m.sqlBuffer)}
	action := "buffer-select"
	if split {
		p.title, p.row = "Split with · "+m.label(), 0
		action = "buffer-pair"
	}
	for i, b := range m.buffers {
		title, detail := b.label(), render.Cell(b.path)
		if b == m.sqlBuffer {
			if split {
				continue
			}
			title = "> " + title
		} else if b == m.split.other {
			title = "Other pane · " + title
		}
		p.add(paletteEntry{title: title, detail: detail, action: action, tab: i})
	}
	m.picker = p
}

type bufferShortcut struct{ key, title, action string }

var bufferActions = []bufferShortcut{
	{"a", "New SQL buffer", "buffer-new"},
	{"o", "Open SQL file", "buffer-open"},
	{"e", "Switch SQL buffer", "buffer-switch"},
	{"f", "Save SQL file", "buffer-save"},
	{"S", "Save SQL file as", "buffer-save-as"},
	{"d", "Close SQL buffer", "buffer-close"},
}

func (m *Model) bufferAction(action string) tea.Cmd {
	switch action {
	case "buffer-new":
		return m.selectBuffer(m.addBuffer(""))
	case "buffer-switch":
		m.listBuffers(false)
	case "buffer-split":
		return m.toggleSQLSplit()
	case "buffer-other":
		return m.selectBuffer(m.split.other)
	case "buffer-left":
		m.resizeSQLSplit(m.sqlDivider() - 4)
	case "buffer-right":
		m.resizeSQLSplit(m.sqlDivider() + 4)
	case "buffer-unpin":
		return m.closeSQLPane()
	case "buffer-open", "buffer-save-as":
		return m.promptPath(action == "buffer-open")
	case "buffer-save":
		if m.path == "" {
			return m.promptPath(false)
		}
		return m.saveSQLFile(m.path, m.file)
	case "buffer-close":
		return m.closeBuffer(false)
	}
	return nil
}

func (m *Model) closeBuffer(discard bool) tea.Cmd {
	// A queued F5 may have arrived during discard confirmation.
	if m.cancelQuery != nil {
		m.notify("SQL running", "Cancel with Ctrl+X before closing this buffer.")
		return nil
	}
	if !discard && m.dirty() {
		m.confirmDiscard("Close SQL buffer?", closeBufferDialog)
		return nil
	}
	index := slices.Index(m.buffers, m.sqlBuffer)
	m.buffers = slices.Delete(m.buffers, index, index+1)
	if m.split.other != nil {
		return m.closeSQLPane()
	}
	if len(m.buffers) == 0 {
		return m.selectBuffer(m.addBuffer(""))
	}
	return m.selectBuffer(m.buffers[min(index, len(m.buffers)-1)])
}

func (m *Model) confirmDiscard(title string, mode dialogMode) {
	m.dialog = &dialog{mode: mode, title: title, lines: []string{"Discard unsaved changes?", m.label(), render.Cell(m.path)}}
}

// Quit can originate in any overlay. Keep this prompt above it, so Esc
// returns to the same dialog or picker, including its unfinished input.
func (m *Model) requestQuit() tea.Cmd {
	d := &dialog{mode: quitBuffersDialog, title: "Quit with unsaved SQL?"}
	for i, w := range m.tabs {
		for _, b := range w.buffers {
			if b.dirty() {
				d.lines = append(d.lines, fmt.Sprintf("Tab %d · %s · %s", i+1, w.title(), b.label()))
			}
		}
	}
	if len(d.lines) == 0 {
		return tea.Quit
	}
	m.quitPrompt = d
	return nil
}
