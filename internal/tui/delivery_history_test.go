package tui

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/export"
	"github.com/lealencar/lazydb/internal/receipts"
	"github.com/lealencar/lazydb/internal/render"
)

func TestDeliveryHistoryTUI(t *testing.T) {
	m, drive, _ := reportApp(t, "SELECT id, 'private_cell' AS email FROM orders ORDER BY id LIMIT 2")
	key := bookmarkKeys(m, drive)
	dir := t.TempDir()
	list := func(n int) []receipts.Entry {
		t.Helper()
		items, err := receipts.ForTarget(t.Context(), "", true)
		if err != nil || len(items) != n {
			t.Fatal(items, err)
		}
		return items
	}
	key(":")
	drive(startSQL(t, m, "SELECT 1 AS id, 'private_cell' AS email"))
	key(controlKey('o'))
	m.columnGrid().Arrange([]render.Column{{Index: 1}, {Index: 0}})
	key(controlKey('o'))
	grid := func(name string) {
		t.Helper()
		m.startExport("results", "json")
		key(tea.KeyF4, tea.KeySpace, tea.KeyEnter, tea.PasteMsg{Content: filepath.Join(dir, name)}, tea.KeyEnter, controlKey('y'), tea.KeyEscape)
	}
	grid("private_optout.json")
	list(0)
	m.KeepReceipts(5)
	grid("private_optout.json")
	list(0)
	grid("private_saved.json")
	e := list(1)[0]
	if e.Source != "tui" || e.Verification != "unchecked" || e.Metadata.Scope != "loaded_result" || e.Files[0].Format != "json" || !slices.Equal(e.Metadata.MaskedColumns, []int{0}) {
		t.Fatal(e)
	}
	pickReport(t, m, drive)
	reviewReport(t, m, "email", filepath.Join(dir, "private_export.csv"), filepath.Join(dir, "private_export.html"))
	key(controlKey('y'))
	list(1)
	key("e", controlKey('y'))
	e = list(2)[0]
	if e.Source != "tui" || e.Report != "orders" || e.RowCount != 2 || len(e.Files) != 2 || e.HasPaths() || !slices.Equal(e.Metadata.MaskedColumns, []int{1}) {
		t.Fatal(e)
	}
	path, err := config.Path()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(filepath.Dir(path), "report-history", "receipts.db"))
	if err != nil || bytes.Contains(data, []byte("private_")) || bytes.Contains(data, []byte("email")) || bytes.Contains(data, []byte("SELECT")) {
		t.Fatal("private fields in TUI history", err)
	}
	m.profileName = "reader"
	if m.deliveryHistory().keep != 0 {
		t.Fatal("another profile inherited opt-in")
	}
}

func TestDeliveryHistoryScopedTabs(t *testing.T) {
	m, _, _ := reportApp(t, "SELECT 1")
	m.cfg.Connections = []config.Connection{{Name: "north"}, {Name: "south"}}
	m.cfg.Clients = []config.Client{{Name: "A", Profiles: []string{"north"}}, {Name: "B", Profiles: []string{"south"}}}
	m.profileName, m.clientName = "north", "A"
	m.KeepReceipts(5)
	job := m.deliveryHistory()
	m.addWorkspaceFor(m.dsn, nil, &m.cfg.Connections[1])
	if m.deliveryHistory().keep != 0 {
		t.Fatal("same URL inherited another client's setting")
	}
	page := &exportDraft{page: 2, partial: true, format: "markdown"}
	fields := []export.Field{{Index: 2}, {Index: 0, Mask: true}}
	// Completion belongs to the original tab, even if the UI changed tabs.
	for range 2 {
		if warning := job.grid(t.Context(), page, fields, 1); warning != "" {
			t.Fatal(warning)
		}
	}
	entries, err := receipts.ForTarget(t.Context(), "north", false)
	if err != nil || len(entries) != 1 || entries[0].Metadata.Scope != "table_page" || !entries[0].Truncated || !slices.Equal(entries[0].Metadata.MaskedColumns, []int{1}) {
		t.Fatal(entries, err)
	}
	if entries, err := receipts.ForTarget(t.Context(), "south", false); err != nil || len(entries) != 0 {
		t.Fatal(entries, err)
	}
	m.activate(0)
	page.full = true
	if warning := m.deliveryHistory().grid(t.Context(), page, fields, 201); warning != "" {
		t.Fatal(warning)
	}
	entries, err = receipts.ForTarget(t.Context(), "north", false)
	if err != nil || len(entries) != 2 || entries[0].Metadata.Scope != "table_result" || entries[0].Truncated || entries[0].RowCount != 201 {
		t.Fatal(entries, err)
	}
}
