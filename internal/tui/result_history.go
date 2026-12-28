package tui

import "github.com/lealencar/lazydb/internal/db"

// Invalidate queued batches when reconnecting.
func (w *sqlBuffer) stopQuery() {
	if w.cancelQuery != nil {
		w.cancelQuery()
		w.cancelQuery = nil
	}
}

// Result shortcuts never submit SQL or replace the draft. Let the editor
// handle ordinary input, including the preview key while typing.
func (m *Model) resultKey(key string) bool {
	switch key {
	case "f11":
		m.openComparison()
		return true
	case "f8", "f9":
		delta := -1
		if key == "f9" {
			delta = 1
		}
		if m.queryeditor.MoveResult(delta) {
			m.showResult()
		}
		return true
	case m.keyLabel["V"]:
		if m.queryeditor.Browsing() {
			m.previewResultSQL()
			return true
		}
	}
	return false
}

// Both a completed run and a restored grid own the status and demo shortcut.
// SetStatus clears the elapsed time of the previous execution.
func (m *Model) showResult() {
	m.demoResults = m.dsn == db.DemoDSN && m.queryeditor.ResultSQL() == db.DemoQuery
	if m.demoResults {
		m.statusbar.SetStatus("")
	} else {
		m.statusbar.SetStatus(m.queryeditor.Results().Summary())
	}
}

func (m *Model) previewResultSQL() {
	if sql := m.queryeditor.ResultSQL(); sql != "" {
		m.dialog = &dialog{title: "Result SQL", lines: m.sqlPreviewLines(sql), copyText: sql}
	}
}
