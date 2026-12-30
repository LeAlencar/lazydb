package tui

import (
	"context"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/lealencar/lazydb/internal/theme"
)

// A selection can have three independent replies. Page changes replace only
// the page request, while a new selection cancels the entire group.
type tabWork uint16

const (
	schemaWork tabWork = 1 << iota
	pageWork
	metadataWork
	countWork
	sqlWork
	searchWork
	exportWork
	connectionWork
	reportWork
)

type tabActivity struct {
	running, failed tabWork
	unread          bool
}

func (a *tabActivity) beginWork(work tabWork) {
	if a.running == 0 {
		a.failed = 0
	}
	a.failed &^= work
	a.running |= work
	a.unread = false
}

// Selection cancellation is handled on the UI thread. The request router
// drops cancelled replies, so they cannot clear their own activity markers.
func (w *workspace) startSelection() {
	ctx, cancel := context.WithCancel(w.catalogCtx)
	w.selection = ctx
	w.cancelSelection = func() {
		cancel()
		if w.selection == ctx {
			const selectionWork = pageWork | metadataWork | countWork
			w.running &^= selectionWork
			w.failed &^= selectionWork
		}
	}
}

func (a *tabActivity) beginTableLoad(metadata, count bool) {
	work := pageWork
	if metadata {
		work |= metadataWork
		if count {
			work |= countWork
		}
	}
	a.beginWork(work)
}

func (m *Model) loadSchemas() tea.Cmd {
	// Coalesce repeated manual refreshes. A schema-changing statement
	// always supersedes any older catalog read.
	if m.running&schemaWork != 0 {
		return nil
	}
	return m.reloadCatalog(false)
}

func (m *Model) reloadCatalog(afterSQL bool) tea.Cmd {
	m.discardCatalog()
	catalog := m.metadata()
	m.beginWork(schemaWork)
	m.sidebar.StartLoading()
	return tea.Batch(loadSchemasCmd(m.catalogCtx, catalog, afterSQL), m.beginProgress())
}

// Replies reach the owning workspace only after cancellation and target
// checks. Hold failures until all overlapping requests settle, even when
// the last reply is successful. A partial result never calls finishWork.
func (m *Model) finishWork(work tabWork, failed bool) {
	if m.running&work == 0 {
		return
	}
	m.running &^= work
	if m.running&(schemaWork|sqlWork) == 0 {
		m.stopProgress()
	}
	if failed {
		m.failed |= work
	}
	m.unread = m.workspace != m.tabs[m.current] && m.running == 0 && m.failed == 0
}

// The palette can name the work even when the tab itself has only a few
// columns. Derive this on each draw so cached search results stay current.
func (w *workspace) activityLabel() string {
	work := w.running
	if work == 0 {
		work = w.failed
	}
	var label string
	switch {
	case work&sqlWork != 0:
		label = "SQL"
	case work&exportWork != 0:
		label = "Export"
	case work&reportWork != 0:
		label = "Report"
	case work&searchWork != 0:
		label = "Search"
	case work&pageWork != 0:
		label = "Table load"
	case work&metadataWork != 0:
		label = "Metadata"
	case work&countWork != 0:
		label = "Row count"
	case work&schemaWork != 0:
		label = "Schema"
	case work&connectionWork != 0:
		label = "Connection"
	case w.unread:
		return "Unread"
	default:
		return ""
	}
	if w.running != 0 {
		return label + " running"
	}
	return label + " failed"
}

// Keep a single, static cell for the whole operation. There is no tab
// animation clock and activity changes never move a neighboring hit target.
func (w *workspace) indicator(active bool) string {
	t := theme.Active
	dot, c := theme.Symbol("●", "*"), t.Success
	switch {
	case w.running != 0:
		dot, c = theme.Symbol("◌", "~"), t.Warning
	case w.unread:
		dot, c = theme.Symbol("◆", "#"), t.Secondary
	case w.failed != 0 || w.statusbar.Failed():
		dot, c = "!", t.Error
	case !active || w.pool == nil:
		dot, c = theme.Symbol("○", "-"), t.Muted
	}
	return lipgloss.NewStyle().Foreground(c).Render(dot)
}
