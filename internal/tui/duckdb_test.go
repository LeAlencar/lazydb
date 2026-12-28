//go:build duckdb && cgo && (((linux || darwin) && (amd64 || arm64)) || (windows && amd64))

package tui

import (
	"strings"
	"testing"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db/duckdbtest"
)

func TestDuckDBReadOnlyBrowser(t *testing.T) {
	dsn, _ := duckdbtest.File(t)
	m, dispatch := plainApp(t, &config.Config{}, dsn)
	if m.pool == nil {
		t.Fatal("DuckDB not connected")
	}
	m.focus(panelMain)
	dispatch(m.loadTable("main", "items", 0, true))
	if g, _ := m.tableview.Record(); g.Data == nil || len(g.Data.Rows) != 3 {
		t.Fatal("missing DuckDB rows")
	}
	frame := checkFrame(t, m, 144, 44)
	if !strings.Contains(frame, "DuckDB") || !strings.Contains(frame, "READ ONLY") {
		t.Fatal(frame)
	}
	checkCues(t, m, panelMain)
	entries, _ := m.paletteSource()
	for _, entry := range entries {
		if entry.action == "edit" {
			t.Fatal("offered cell edits")
		}
	}
	m.startEdit()
	if m.dialog == nil || m.dialog.mode != messageDialog {
		t.Fatal("opened edit flow")
	}
}

func TestDuckDBOnlyExportsLoadedRows(t *testing.T) {
	dsn, _ := duckdbtest.File(t)
	m, dispatch := plainApp(t, &config.Config{}, dsn)
	m.focus(panelMain)
	dispatch(m.loadTable("main", "items", 0, true))
	for _, source := range []string{"page", "results"} {
		if source == "results" {
			typeText(m, ":")
			dispatch(startSQL(t, m, "SELECT id FROM items ORDER BY id"))
		}
		m.startExport(source, "csv")
		if m.dialog == nil || m.dialog.export == nil || m.dialog.export.canRead() ||
			!strings.Contains(m.dialog.export.unavailable, "row limit") {
			t.Fatalf("expected only a snapshot for %s", source)
		}
		m.dialog = nil
	}
}
