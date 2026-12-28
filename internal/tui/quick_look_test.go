package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/tui/components/sidebar"
)

func TestQuickLookExplorerCacheAndFilter(t *testing.T) {
	m := testApp(t)
	m.reducedMotion = true
	catalog := &countingCatalog{column: "cached_field"}
	m.pool = catalog
	if _, err := m.metadata().DescribeTable(t.Context(), "public", "daily orders"); err != nil {
		t.Fatal(err)
	}
	m.sidebar.SetSchemas([]sidebar.SchemaEntry{{Name: "public", Tables: []db.TableInfo{
		{Name: "daily totals", IsView: true}, {Name: "daily orders"},
	}}})
	press := func(code rune) {
		t.Helper()
		if cmd := step(&m, tea.KeyPressMsg{Code: code}); cmd != nil {
			t.Fatalf("%c scheduled work", code)
		}
	}
	press(tea.KeySpace)
	if frame := checkFrame(t, &m, 32, 12); !strings.Contains(frame, "Select a table") {
		t.Fatal(frame)
	}
	press(tea.KeyEscape)
	press(tea.KeyDown)
	press(tea.KeySpace)
	frame := checkFrame(t, &m, 80, 24)
	for _, want := range []string{"View", "public.daily totals", "Unavailable", "No cached columns"} {
		if !strings.Contains(frame, want) {
			t.Fatal(frame)
		}
	}
	press(tea.KeyEscape)
	typeText(&m, "/daily ")
	press(tea.KeyDown)
	before := ansi.Strip(m.View().Content)
	if !m.sidebar.Filtering() || m.looking() || !strings.Contains(before, "daily ") {
		t.Fatal("space left the filter", before)
	}
	press(tea.KeyF2)
	frame = checkFrame(t, &m, 80, 24)
	if !strings.Contains(frame, "public.daily orders") || !strings.Contains(frame, "cached_field") {
		t.Fatal(frame)
	}
	press(tea.KeyEscape)
	if !m.sidebar.Filtering() || before != ansi.Strip(m.View().Content) {
		t.Fatal("filter or selection changed")
	}
	typeText(&m, "tot")
	press(tea.KeyF2)
	if frame = checkFrame(t, &m, 80, 24); !strings.Contains(frame, "daily totals") || strings.Contains(frame, "cached_field") {
		t.Fatal(frame)
	}
	if catalog.catalogCounts != (catalogCounts{descriptions: 1}) || m.running != 0 {
		t.Fatal("preview queried catalog", catalog.catalogCounts)
	}
	press(tea.KeyEscape)
	m.tableview.SetLoading("public", "daily totals")
	m.tableview.SetData(&db.QueryResult{Columns: []string{"id", "amount"}})
	m.tableview.SetStructure([]db.ColumnInfo{
		{Name: "internal", DataType: "secret"}, {Name: "id", DataType: "int", IsPrimary: true},
	})
	press(tea.KeyF2)
	frame = checkFrame(t, &m, 80, 24)
	if !strings.Contains(frame, "Partial") || !strings.Contains(frame, "PK · int") ||
		!strings.Contains(frame, "amount") || strings.Contains(frame, "secret") || strings.Contains(frame, "internal") {
		t.Fatal("used the wrong descriptor or exposed a field outside SELECT *", frame)
	}
}

func TestQuickLookTableNoRelatedRead(t *testing.T) {
	m, drive := plainApp(t, &config.Config{}, db.DemoDSN)
	key := bookmarkKeys(m, drive)
	key(tea.KeyDown, tea.KeyRight, tea.KeyF7, tea.KeySpace, tea.KeyEnter)
	before := m.tableview.Bookmark()
	// The inspector has a relationship but no outstanding request. Even
	// resizing across its breakpoint must not trigger a read from Quick Look.
	m.relatedPreview = true
	for _, event := range []tea.Msg{
		tea.KeyPressMsg{Code: tea.KeySpace}, tea.WindowSizeMsg{Width: 32, Height: 12},
		tea.WindowSizeMsg{Width: 144, Height: 44}, tea.KeyPressMsg{Code: tea.KeyHome},
		tea.MouseWheelMsg{Button: tea.MouseWheelDown}, tea.KeyPressMsg{Code: tea.KeyEscape},
	} {
		if cmd := step(m, event); cmd != nil || m.preview.data != nil {
			t.Fatalf("unexpected work for %T", event)
		}
		if m.looking() {
			view := ansi.Strip(m.View().Content)
			if strings.Contains(view, "customer_id") || strings.Contains(view, "GROUP BY") || !strings.Contains(view, "154.25") {
				t.Fatal(view)
			}
		}
	}
	if m.dialog != nil || !reflect.DeepEqual(before, m.tableview.Bookmark()) {
		t.Fatal("dismissal changed the page or selection")
	}
	m.relatedPreview = false
	key(tea.KeyEscape, tea.KeySpace)
	checkCues(t, m, panelSidebar, "Quick Look", "main.orders", "PK", "1 hidden", "esc back")
	if view := checkFrame(t, m, 144, 44); strings.Contains(view, "customer_id") || strings.Contains(view, "154.25") {
		t.Fatal("explorer revealed a hidden column or row", view)
	}
	key(tea.KeyEscape, tea.KeyUp)
	// The demo driver handles database replies. Deliver the Explorer's
	// TableSelectedMsg first so that it actually opens the next table.
	open := step(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if open == nil {
		t.Fatal("Enter did not select a table")
	}
	drive(step(m, open()))
	if m.tableview.TableName() != "customers" || len(m.back) != 1 {
		t.Fatal("expected orders in navigation history")
	}
	key(tea.KeyEscape, tea.KeyDown, tea.KeySpace)
	if view := checkFrame(t, m, 80, 24); !strings.Contains(view, "main.orders") || !strings.Contains(view, "1 hidden") || strings.Contains(view, "customer_id") {
		t.Fatal("lost the trail's projection", view)
	}
}

func TestQuickLookPartialEmptyAndReplacedResults(t *testing.T) {
	m, _ := plainApp(t, &config.Config{}, db.DemoDSN)
	typeText(m, ":")
	space, esc := tea.KeyPressMsg{Code: tea.KeySpace}, tea.KeyPressMsg{Code: tea.KeyEscape}
	data := &db.QueryResult{Columns: []string{"value"}}
	m.queryeditor.AddBatch("empty", render.NewGrid(data), false)
	step(m, controlKey('o'))
	step(m, space)
	checkCues(t, m, panelQuery, "No rows loaded", "esc back")
	step(m, esc)
	step(m, esc)
	const sql = "WITH RECURSIVE seq(n) AS (VALUES(1) UNION ALL SELECT n+1 FROM seq WHERE n<300) SELECT n FROM seq"
	for _, cancel := range []bool{true, false} {
		next := step(m, startSQL(t, m, sql)())
		step(m, controlKey('o'))
		step(m, space)
		checkCues(t, m, panelQuery, "Partial", "^X cancel", "#1 n")
		if cancel {
			step(m, controlKey('x'))
			step(m, next())
			if m.looking() || m.queryeditor.Browsing() || m.cancelQuery != nil {
				t.Fatal("cancelled result remained visible")
			}
			continue
		}
		for next != nil {
			next = step(m, next())
		}
		checkCues(t, m, panelQuery, "Row 1/300", "Loaded")
	}
	m.queryeditor.AddBatch("other", render.NewGrid(data), false)
	step(m, tea.WindowSizeMsg{Width: 80, Height: 24})
	if m.looking() {
		t.Fatal("stale result survived replacement")
	}
}

func TestQuickLookReportOfflineAndOutOfOrder(t *testing.T) {
	m, drive, file := reportApp(t, "SELECT {{first:int}}, {{first:int}}, 'private SQL' AS email")
	reportProfiles(t, m)
	m.profileName, m.production = "first", true
	for i := range 12 {
		path := filepath.Join(filepath.Dir(file), fmt.Sprintf("orders_%02d.sql", i))
		if err := os.WriteFile(path, []byte("SELECT {{other:date}}"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	key := bookmarkKeys(m, drive)
	key(":", controlKey('k'), "saved reports", tea.KeyEnter, "orders ")
	if m.picker == nil || m.picker.filter != "orders " || m.looking() {
		t.Fatal("space intercepted in picker")
	}
	key(tea.KeyBackspace)
	before := m.picker
	f2 := tea.KeyPressMsg{Code: tea.KeyF2}
	late := step(m, f2)()
	key(tea.KeyEscape)
	for range 10 {
		key(tea.KeyDown)
	}
	frame := checkFrame(t, m, 32, 12)
	if before.row != 10 || !strings.Contains(frame, "F2 Quick Look") {
		t.Fatal(frame)
	}
	key(f2, late)
	view := checkFrame(t, m, 32, 12)
	for _, want := range []string{"Quick Look", "PROD", "orders_09", "other", "date", "Offline"} {
		if !strings.Contains(view, want) {
			t.Fatal(view)
		}
	}
	if strings.Contains(view, "first") || m.running != 0 {
		t.Fatal("stale template replaced the newer one", view)
	}
	key(tea.KeyEscape)
	if m.picker != before || m.picker.row != 10 || frame != ansi.Strip(m.View().Content) {
		t.Fatal("picker selection, scroll or filter changed")
	}
	key(controlKey('u'), f2)
	view = checkFrame(t, m, 100, 32)
	for _, want := range []string{"1 required", "first", "int", "1 mask"} {
		if !strings.Contains(view, want) {
			t.Fatal(view)
		}
	}
	for _, private := range []string{"private SQL", "email", "SELECT", "Marina", "São Paulo"} {
		if strings.Contains(view, private) {
			t.Fatal("leaked template or background", view)
		}
	}
	key(tea.KeyEscape)
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	key(f2)
	if view := checkFrame(t, m, 32, 12); !strings.Contains(view, "Unavailable") || strings.Contains(view, "int") {
		t.Fatal(view)
	}
	key(tea.KeyEscape, tea.KeyDown, tea.KeyEnter)
	if m.picker != nil || m.dialog == nil || m.dialog.report == nil || m.dialog.report.stage != editingReport {
		t.Fatal("Enter no longer opens the selected report")
	}
}
