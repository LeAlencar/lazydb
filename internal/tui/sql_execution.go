package tui

import (
	"errors"

	tea "charm.land/bubbletea/v2"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/tui/components/queryeditor"
)

// Submission is itself asynchronous. Consume the token only in the original
// editor, even when two buffers submit identical text before either reply.
func (m *Model) takeSubmission(msg queryeditor.ExecuteQueryMsg) tea.Cmd {
	for _, b := range m.buffers {
		if b.queryeditor.TakeRun(msg) {
			return m.submitSQL(b, msg.Query)
		}
	}
	return nil // cancelled, closed or reconnected
}

func (m *Model) submitSQL(b *sqlBuffer, sql string) tea.Cmd {
	m.demoStartup = false
	if m.pool == nil {
		m.statusbar.SetStatus("not connected")
		b.queryeditor, _ = b.queryeditor.Update(queryeditor.QueryErrMsg{Err: errors.New("Not connected. Press F12 to reconnect.")})
		return nil
	}
	if !m.production && !queryeditor.HasTemplateMarker(sql, m.pool.Driver()) {
		return m.executeSQL(b, sql)
	}
	// A confirmation belongs in the initiating editor, even when its
	// contents are visible beside the active draft.
	if b != m.sqlBuffer {
		b.review = sql
		m.statusbar.SetStatus("Review SQL · " + b.label())
		return nil
	}
	return m.reviewSQL(sql)
}

// Selecting a buffer can resume a review, never start execution.
func (m *Model) reviewSQL(sql string) tea.Cmd {
	if cmd, handled := m.promptTemplate(sql); handled {
		return cmd
	}
	if m.dialog != nil {
		m.queryeditor.CancelRun()
		m.statusbar.SetStatus("busy · query cancelled")
		return nil
	}
	m.confirmSQL(sql)
	return nil
}

func (w *workspace) hasRunningSQL() bool {
	for _, b := range w.buffers {
		if b.cancelQuery != nil {
			return true
		}
	}
	return false
}

func (m *Model) receiveSQL(msg queryMsg) tea.Cmd {
	b := msg.buffer
	var cmd tea.Cmd
	if msg.err == nil {
		b.queryeditor.AddBatch(msg.query, msg.batch, msg.next != nil)
		result, _ := b.queryeditor.SelectedResult()
		if msg.next != nil {
			if b == m.sqlBuffer {
				m.statusbar.SetRunning(result.Summary() + " · ctrl+x cancel")
			}
			return msg.next
		}
		if queryeditor.ChangesCatalog(msg.query, m.pool.Driver()) {
			cmd = m.reloadCatalog(true)
		}
		if b == m.sqlBuffer {
			m.statusbar.SetStatus(result.Summary())
		}
	} else {
		b.queryeditor, _ = b.queryeditor.Update(queryeditor.QueryErrMsg{Err: msg.err, Query: msg.query})
		if b == m.sqlBuffer {
			m.statusbar.SetStatus("query failed")
		}
	}
	b.stopQuery()
	if msg.err != nil {
		m.failed |= sqlWork
	}
	if !m.hasRunningSQL() {
		m.finishWork(sqlWork, msg.err != nil)
	}
	b.demoResults = m.dsn == db.DemoDSN && msg.err == nil && msg.query == db.DemoQuery
	if b == m.sqlBuffer {
		if b.demoResults {
			m.statusbar.SetStatus("")
		} else {
			m.statusbar.SetExecDuration(msg.duration)
		}
	} else if m.cancelQuery == nil {
		status := "complete · "
		if msg.err != nil {
			status = "query failed · "
		}
		m.statusbar.SetStatus(status + b.label())
	}
	return cmd
}
