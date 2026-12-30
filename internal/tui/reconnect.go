package tui

import (
	"context"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/sshtunnel"
)

type openBackend func(context.Context, string, bool, *sshtunnel.Config) (db.Backend, error)

type connectionMsg struct {
	secretID string
	pool     db.Backend
	latency  time.Duration
	err      error
	claim    func() bool
}

// Keep the tab slot, but retire its request owner. Even commands queued
// before a database call (F5, follow, refresh) still point at the old owner.
// Reuse the original target or reference and route, never the current selection.
func (m *Model) reconnect() tea.Cmd {
	if !m.hasTarget() || m.cancelConnect != nil {
		return nil
	}
	if m.hasRunningSQL() {
		if m.cancelQuery == nil {
			m.notify("SQL running", "Switch buffers with Ctrl+B e and cancel running queries before reconnecting.")
		} else {
			m.statusbar.SetRunning("cancel SQL with ctrl+x before reconnecting")
		}
		return nil
	}

	old := m.workspace
	old.close()
	w := newWorkspace(old.dsn, old.ssh)
	w.clientName = old.clientName
	w.profileName, w.production, w.keyring = old.profileName, old.production, old.keyring
	w.skipCount, w.secretProfile = old.skipCount, old.secretProfile
	if old.secretProfile == nil {
		w.queries = old.queries
	}
	w.sqlBuffer, w.buffers, w.bufferNumber = old.sqlBuffer, old.buffers, old.bufferNumber
	w.split = old.split
	w.panes = old.panes
	w.setSQLTarget("offline")
	w.showQuery, w.fullQuery, w.hideExplorer = old.showQuery, old.fullQuery, old.hideExplorer
	w.zoomed, w.customWidth, w.customHeight = old.zoomed, old.customWidth, old.customHeight
	w.activePanel = old.activePanel
	m.tabs[m.current], m.workspace = w, w
	m.focus(w.activePanel)
	m.snapLayout()
	w.statusbar.SetStatus("reconnecting…")
	return m.connectCmd()
}

func (m *Model) connectCmd() tea.Cmd {
	m.beginWork(connectionWork)
	owner, cancel := context.WithCancel(m.session)
	m.cancelConnect = cancel
	open, target, ssh := m.open, m.dsn, m.ssh
	profile, restore := m.secretProfile, m.restoreSecret
	name := clientProfileKey(m.clientName, m.profileName)
	return request(owner, 15*time.Second, func(ctx context.Context) tea.Msg {
		if ctx.Err() != nil {
			return connectionMsg{err: ctx.Err()}
		}
		dsn := target
		var id string
		if profile != nil {
			resolved, err := profile.ResolveDSNContext(ctx)
			if err != nil {
				return connectionMsg{err: secretLookupProblem(err)}
			}
			dsn = resolved
			id = dsnID(dsn)
			if restore != nil && sessionTarget(name, id, ssh) != restore.Target {
				return connectionMsg{err: secretTargetChanged}
			}
		}
		// A driver can take time to unwind a dial. Bound the wait and
		// leave cleanup of a late pool with the goroutine that opened it.
		ready := make(chan connectionMsg)
		go func() {
			start := time.Now()
			pool, err := open(ctx, dsn, false, ssh)
			if profile != nil && err != nil {
				err = secretConnectionProblem(err)
				id = ""
			}
			select {
			case ready <- connectionMsg{secretID: id, pool: pool, latency: time.Since(start), err: err}:
			case <-ctx.Done():
				if pool != nil {
					pool.Close()
				}
			}
		}()
		select {
		case <-ctx.Done():
			return connectionMsg{err: ctx.Err()}
		case msg := <-ready:
			if ctx.Err() != nil {
				msg.err = ctx.Err()
			}
			if msg.pool != nil {
				// Bubble Tea may drop a queued reply on shutdown. Until
				// the UI takes ownership, cancellation closes the pool.
				msg.claim = context.AfterFunc(owner, msg.pool.Close)
			}
			return msg
		}
	})
}

func (w *workspace) finishConnect(msg connectionMsg) {
	if msg.err == nil && msg.claim != nil {
		msg.claim()
	}
	if w.cancelConnect != nil {
		w.cancelConnect()
		w.cancelConnect = nil
	}
}

// Close can wait for checked-out connections. Cancel all requests immediately
// and never wait for a driver on the event loop.
func (w *workspace) close() <-chan struct{} {
	// The session's Done channel can wake a writer before cancellation
	// reaches its child context. Stop the report before announcing shutdown.
	if d := w.dialog; d != nil && d.report != nil && d.cancel != nil {
		d.cancel()
	}
	w.stopMotion()
	w.cancelSession()
	w.discardCatalog()
	w.closeEnvironment()
	w.closeComparison()
	for _, b := range w.buffers {
		b.queryeditor.ClearResults()
	}
	pool := w.pool
	var writer *exportDraft
	if d := w.dialog; d != nil && d.mode == savingDialog {
		writer = d.export
	}
	if pool == nil && writer == nil && w.running&reportWork == 0 {
		return nil
	}
	w.pool = nil
	done := make(chan struct{})
	go func() {
		defer close(done)
		writer.waitForExport()
		// Allow a cancelled report to discard incomplete files before shutdown.
		w.reportWrite.Lock()
		w.reportWrite.Unlock()
		if pool != nil {
			pool.Close()
		}
	}()
	return done
}

func (m Model) Close() {
	m.stopHealth()
	m.inbox.hide()
	m.inbox.stop()
	m.connmanager.SetActive(false)
	var pending []<-chan struct{}
	for _, tab := range m.tabs {
		if done := tab.close(); done != nil {
			pending = append(pending, done)
		}
	}
	// Use one shutdown budget for the entire terminal, regardless of tab count.
	deadline := time.After(2 * time.Second)
	for _, done := range pending {
		select {
		case <-done:
		case <-deadline:
			return
		}
	}
}
