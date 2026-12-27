package tui

import (
	"context"
	"slices"

	tea "charm.land/bubbletea/v2"
	"github.com/lealencar/lazydb/internal/db"
)

// Create and retire snapshots on the event loop. A command captures both
// the cache and its owner before starting, even if it runs after a refresh.
func (w *workspace) metadata() *db.CatalogCache {
	if w.catalog == nil {
		w.catalogCtx, w.cancelCatalog = context.WithCancel(w.session)
		w.catalog = db.NewCatalogCache(w.pool)
	}
	return w.catalog
}

func (w *workspace) discardCatalog() {
	if w.catalog == nil {
		return
	}
	w.cancelCatalog()
	w.catalog.Discard()
	w.catalog = nil
	w.running &^= schemaWork
	if w.cancelSelection != nil {
		w.cancelSelection()
		w.selection, w.cancelSelection, w.cancelPage = nil, nil, nil
	}
	if w.picker != nil && (w.picker.catalog || w.picker.cancel != nil) {
		w.closePicker()
	}
	w.queryeditor.DismissCompletion()
	w.preview = previewRequest{}
	w.tableview.SetRelated(nil)
}

func (m *Model) refreshTable() tea.Cmd {
	loading := m.running&schemaWork != 0
	m.discardCatalog()
	var schemas tea.Cmd
	if loading {
		schemas = m.loadSchemas()
	}
	t := m.currentTable()
	return tea.Batch(schemas, m.loadTable(t.Schema, t.Table, m.tableview.CurrentPage(), true))
}

// Keep the existing grid until the user asks for rows. Restart a pending
// load, or just renew relationships and indexes for the displayed page.
func (m *Model) resumeSelection() tea.Cmd {
	t := m.currentTable()
	if t.Table == "" || m.selection != nil {
		return nil
	}
	visible := false
	for _, schema := range m.sidebar.Schemas() {
		if schema.Name == t.Schema {
			visible = slices.ContainsFunc(schema.Tables, func(table db.TableInfo) bool { return table.Name == t.Table })
			break
		}
	}
	if !visible {
		m.tableview.SetError("Table no longer visible in the catalog")
		m.layout()
		return nil
	}
	if m.tableview.Loading() {
		return m.loadView(t.Schema, t.Table, m.tableview.Bookmark(), true)
	}
	if g, _ := m.tableview.Record(); g.Data != nil {
		catalog := m.metadata()
		m.startSelection()
		m.beginWork(metadataWork)
		m.tableview.StartMetadata()
		return loadMetadataCmd(m.selection, catalog, t.Schema, t.Table)
	}
	return nil
}
