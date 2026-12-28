package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/lealencar/lazydb/internal/bookmark"
	"github.com/lealencar/lazydb/internal/db"
)

func TestPalettePreviewUsesDisplayMetadataOnly(t *testing.T) {
	m := scaleModel(t)
	m.pool = unicodeTab{} // No implementation for queries or catalog reads.
	m.profileName, m.production = "north", true
	m.cfg.Keybindings = map[string]string{"edit": "E", "preview": "v"}
	m.configureKeys()
	m.cfg.Snippets = map[string]string{"Recent": "SELECT 'private-snippet'"}
	m.queryeditor.SetQuery("SELECT 'private-draft'")
	dir := t.TempDir()
	m.path = filepath.Join(dir, "notes.sql")
	m.tableview.SetLoading("sales", "orders")
	m.tableview.SetData(&db.QueryResult{Columns: []string{"city"}, Rows: [][]string{{"private-cell"}}})
	m.focus(panelMain)
	step(m, controlKey('k'))
	if p := m.palettePreview(paletteEntry{action: "result-sql"}); p.shortcut != "v" {
		t.Fatal("result preview ignored the custom key")
	}
	for _, e := range m.matches() {
		p := m.palettePreview(e)
		if p.target == "" || p.scope == "" || p.effect == "" {
			t.Fatalf("missing preview for %s", e.action)
		}
		if e.action == "edit" && (p.target != "sales.orders.city" || p.shortcut != "E" || !p.production) {
			t.Errorf("wrong edit target or remapped key: %+v", p)
		}
	}
	for _, filter := range []string{"edit selected cell", "recent", "save sql file", "export table page as html", "filter by selected cell"} {
		step(m, controlKey('u'))
		if step(m, tea.PasteMsg{Content: filter}) != nil || len(m.matches()) == 0 {
			t.Fatalf("missing match or unexpected work for %q", filter)
		}
		// Render the palette alone. The underlying editor and grid can show
		// private values outside the overlay.
		view := ansi.Strip(m.switcherView(""))
		if strings.Contains(view, "private-") || !strings.Contains(view, "Preview") || m.dialog != nil {
			t.Fatalf("unexpected preview for %q\n%s", filter, view)
		}
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
		t.Fatal("preview changed the destination directory", err)
	}
	for _, e := range []paletteEntry{
		{action: "restore", title: "private-history", value: "private-query"},
		{action: "drop-filter", title: "city = private-filter"},
		{action: "review-bookmark", bookmark: &bookmark.Entry{Name: "Sales", SQL: "private-bookmark"}, detail: "private-description"},
	} {
		p := m.palettePreview(e)
		if p.effect == "" || strings.Contains(fmt.Sprint(p), "private-") {
			t.Fatalf("unsafe preview for %s", e.action)
		}
	}
}

func TestPalettePreviewDestinationAndMouse(t *testing.T) {
	m := scaleModel(t)
	m.mouseEnabled = true
	origin := m.workspace
	for range 10 {
		m.addWorkspace("synthetic")
	}
	m.activate(0)
	dest := m.tabs[1]
	dest.pool, dest.production = clickHouseTab{}, true
	dest.profileName = "東京 " + strings.Repeat("Cafe\u0301 👩‍💻 ", 12)
	step(m, controlKey('k'))
	step(m, tea.MouseWheelMsg{Button: tea.MouseWheelDown, X: 20, Y: 10})
	for _, size := range [][2]int{{32, 12}, {107, 20}, {108, 15}, {108, 16}, {144, 44}} {
		view := checkFrame(t, m, size[0], size[1])
		if !utf8.ValidString(view) || !strings.Contains(view, "東京") || !strings.Contains(view, "READ ONLY") ||
			!strings.Contains(view, "PROD") || !strings.Contains(view, "Switch to this tab") {
			t.Fatal("missing destination guard or identity", view)
		}
		for y, line := range strings.Split(view, "\n") {
			if i := strings.Index(line, "Switch to this tab"); i >= 0 {
				click := tea.MouseClickMsg{Button: tea.MouseLeft, X: ansi.StringWidth(line[:i]), Y: y}
				if step(m, click) != nil || m.picker == nil || m.picker.row != 1 || m.workspace != origin {
					t.Fatal("clicking preview selected a row or dismissed the palette")
				}
			}
		}
	}
	// The list itself still handles clicks in the expanded dialog.
	l := m.switcherSize(len(m.matches()))
	step(m, tea.MouseClickMsg{Button: tea.MouseLeft, X: (m.width-l.width)/2 + 4, Y: (m.height-l.height)/2 + 4})
	if m.workspace != dest || origin.picker != nil {
		t.Fatal("click did not select the previewed tab")
	}
}

func TestPalettePreviewReportAndBookmarkReviews(t *testing.T) {
	m, drive, _ := reportApp(t, "SELECT 'private-template' AS name")
	enter := tea.KeyPressMsg{Code: tea.KeyEnter}
	key := bookmarkKeys(m, drive)
	key(controlKey('k'), "reports", tea.KeyEnter)
	if view := checkFrame(t, m, 108, 16); !strings.Contains(view, "Review inputs and masks") || strings.Contains(view, "private-template") || m.dialog != nil {
		t.Fatal("highlight loaded a report", view)
	}
	drive(step(m, enter))
	if m.dialog == nil || m.dialog.report == nil || m.dialog.report.stage != editingReport {
		t.Fatal("report selection skipped the form")
	}
	reviewReport(t, m)
	key(tea.KeyEscape)
	m.picker = &switcher{title: "Query bookmarks"}
	m.picker.add(paletteEntry{title: "Cities", action: "review-bookmark", bookmark: &bookmark.Entry{Name: "Cities", SQL: "SELECT 'private-bookmark'"}})
	if view := checkFrame(t, m, 32, 12); !strings.Contains(view, "Review before open or run") || strings.Contains(view, "private-bookmark") {
		t.Fatal("unexpected bookmark preview", view)
	}
	drive(step(m, enter))
	if m.dialog == nil || m.dialog.bookmark == nil || m.dialog.bookmark.stage != bookmarkReview || m.hasRunningSQL() {
		t.Fatal("bookmark selection skipped review")
	}
}

func TestPalettePreviewResizeDefersRelatedLookup(t *testing.T) {
	m, _ := demoApp(t)
	step(m, tea.WindowSizeMsg{Width: 32, Height: 12})
	step(m, controlKey('k'))
	if step(m, tea.WindowSizeMsg{Width: 120, Height: 30}) != nil || m.preview.data != nil {
		t.Fatal("resizing the palette requested the selected row's parent")
	}
	if step(m, tea.KeyPressMsg{Code: tea.KeyEscape}) == nil || m.preview.data == nil {
		t.Fatal("returning to the inspector did not resume its lookup")
	}
}
