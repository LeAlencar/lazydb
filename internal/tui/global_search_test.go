package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/lealencar/lazydb/internal/bookmark"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/tui/components/sidebar"
)

func TestGlobalSearchCatalog(t *testing.T) {
	m, drive := plainApp(t, &config.Config{}, db.DemoDSN)
	key := bookmarkKeys(m, drive)
	key(controlKey('b'), "/", "column:city")
	checkCues(t, m, panelMain, "No matches", "^L load")
	key(controlKey('l'))
	checkCues(t, m, panelMain, "> [column] city", "main.customers")
	key(controlKey('u'), "COLUMN:customer_id")
	checkCues(t, m, panelMain, "[column] customer_id", "main.customers", "main.orders")
	key(controlKey('u'), "column:customers CITY", tea.KeyEnter)
	if name, ok := m.tableview.Column(); !ok || name != "city" || m.currentTable().Table != "customers" || m.activePanel != panelMain {
		t.Fatal("failed to jump to the owning table and column", name)
	}
	key(tea.KeyBackspace)
	if m.currentTable().Table != "orders" {
		t.Fatal("jump bypassed navigation history")
	}
	key(controlKey('b'), "/", "table:main.customers", tea.KeyEnter)
	if m.currentTable().Table != "customers" {
		t.Fatal("qualified table selection failed")
	}
}

func TestGlobalSearchBoundedAndStale(t *testing.T) {
	m, drive := plainApp(t, &config.Config{}, db.DemoDSN)
	m.discardCatalog()
	m.pool.Close()
	fake := &countingCatalog{column: "Café"}
	m.pool = fake
	m.metadata()
	tables := make([]db.TableInfo, 10_000)
	for i := range tables {
		tables[i] = db.TableInfo{Name: fmt.Sprintf("Order%d", i)}
	}
	tables[len(tables)-1].Name = "Order"
	m.sidebar.SetSchemas([]sidebar.SchemaEntry{
		{Name: "北", Tables: tables},
		{Name: "南", Tables: []db.TableInfo{{Name: "Order", IsView: true}}},
	})
	key := bookmarkKeys(m, drive)
	key(controlKey('b'))
	load := step(m, tea.KeyPressMsg{Code: '/'})
	key(tea.PasteMsg{Content: "Order"})
	drive(load)
	hits := m.picker.global.hits
	if len(hits) != globalLimit || !m.picker.global.truncated || hits[0].name != "Order" || hits[0].source != "北" || hits[1].kind != "view" || hits[1].source != "南" {
		t.Fatal("early partial matches hid late exact matches")
	}
	checkCues(t, m, panelMain, "1/100+", "[table] Order", "[view] Order", "北", "南")
	late := step(m, tea.PasteMsg{Content: "5"})()
	key(controlKey('u'), tea.PasteMsg{Content: "view:南"})
	drive(step(m, late))
	if len(m.picker.global.hits) != 1 || m.picker.global.hits[0].kind != "view" || fake.catalogCounts != (catalogCounts{}) {
		t.Fatal("stale results replaced view or typing read the database")
	}
	key(controlKey('u'), tea.PasteMsg{Content: "column:cafe\u0301"})
	cancelled := step(m, controlKey('l'))
	key(tea.KeyEscape)
	drive(cancelled)
	if m.picker != nil || m.running&searchWork != 0 || fake.descriptions != 0 {
		t.Fatal("closed search read metadata")
	}
	key(controlKey('b'), "/", tea.PasteMsg{Content: "column:cafe\u0301"}, controlKey('l'))
	if fake.catalogCounts != (catalogCounts{descriptions: globalColumnLimit}) || len(m.picker.global.hits) != globalColumnLimit || !m.picker.global.missingColumns {
		t.Fatal("unbounded/undisclosed metadata lookups", fake.catalogCounts)
	}
	key(controlKey('u'), tea.PasteMsg{Content: "column:Café Order98"})
	if len(m.picker.global.hits) != 1 || m.picker.global.hits[0].table.Table != "Order98" || fake.descriptions != globalColumnLimit {
		t.Fatal("typing did not reuse cached descriptors")
	}
	stale := step(m, controlKey('u'))()
	m.discardCatalog()
	key(controlKey('k'))
	drive(step(m, stale))
	if !m.picker.commands() || m.running&searchWork != 0 {
		t.Fatal("discarded catalog revived search")
	}
}

func TestGlobalSearchClients(t *testing.T) {
	cfg := clientFixture(t)
	m, drive := startSession(t, cfg)
	key := bookmarkKeys(m, drive)
	original := m.workspace
	key(controlKey('b'), "/", "query:orders")
	frame := checkFrame(t, m, 32, 12)
	for _, want := range []string{"[query] Orders", "North / north-query", "South / south-query", "PROD"} {
		if !strings.Contains(frame, want) {
			t.Fatal("missing scope", frame)
		}
	}
	key(tea.KeyDown, tea.KeyEnter)
	if m.picker == nil || m.picker.client != "South" || m.workspace != original || m.queryeditor.SQL() != "" {
		t.Fatal("inserted a query from another client")
	}
	key(tea.KeyEscape, controlKey('b'), "/", "client:south", tea.KeyEnter)
	if m.picker == nil || m.picker.client != "South" || len(m.tabs) != 1 {
		t.Fatal("client search changed connections")
	}
	key(tea.KeyEscape, controlKey('b'), "/", "report:South sales", tea.KeyEnter)
	frame = checkFrame(t, m, 80, 24)
	if m.dialog == nil || !strings.Contains(frame, "South / south-sales") || strings.Contains(frame, "template-literal") {
		t.Fatal("client report should open offline details", frame)
	}
	key(tea.KeyEscape, controlKey('b'), "/", "query:north orders", tea.KeyEnter)
	if m.queryeditor.SQL() != "SELECT 11" || m.cancelQuery != nil || m.queryeditor.Results() != nil {
		t.Fatal("snippet changed results or inserted the wrong SQL")
	}
	run := step(m, tea.KeyPressMsg{Code: tea.KeyF5})
	key(controlKey('b'), "/", "profile:")
	drive(run)
	if m.dialog == nil || m.dialog.mode != runDialog || m.cancelQuery != nil || m.picker != nil {
		t.Fatal("search interfered with a delayed production guard")
	}
}

func TestGlobalSearchProfileAndBuffers(t *testing.T) {
	cfg := &config.Config{ActiveConnIndex: -1, Connections: []config.Connection{
		{Name: "demo", Env: "UNSET_DEMO"},
		{Name: "東京", SecretRef: "op://work/acme/url", Production: true},
	}}
	m, drive := plainApp(t, cfg, db.DemoDSN)
	log := filepath.Join(t.TempDir(), "provider-log")
	dir, err := filepath.Abs("../secretref/testdata")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	t.Setenv("LAZYDB_FAKE_LOG", log)
	key := bookmarkKeys(m, drive)
	key(controlKey('b'), "/", "profile:東京")
	checkCues(t, m, panelMain, "[profile] 東京", "PROD", "enter highlight")
	key(tea.KeyEnter)
	if !m.connmanager.Active() || m.connmanager.SelectedProfile() != "東京" || len(m.tabs) != 1 || cfg.ActiveConnIndex != -1 {
		t.Fatal("profile choice should only highlight the exact row")
	}
	if _, err := os.Stat(log); !os.IsNotExist(err) {
		t.Fatal("called provider during search")
	}
	key(tea.KeyEscape)
	m.path = "secret-dir/同名.sql"
	origin := m.workspace
	m.addWorkspace("synthetic")
	other := m.addBuffer("SELECT 'buffer-private'")
	other.path = "different-dir/同名.sql"
	m.production = true
	m.activate(0)
	key(controlKey('b'), "/", "buffer:同名")
	checkCues(t, m, panelMain, "[buffer] 同名.sql", "Tab 1 #1", "Tab 2 #2", "PROD")
	frame := checkFrame(t, m, 144, 44)
	if strings.Contains(frame, "-dir") || strings.Contains(frame, "buffer-private") || strings.Contains(frame, "op://") {
		t.Fatal("disclosed paths, provider details or SQL", frame)
	}
	key(tea.KeyDown, tea.KeyEnter)
	if m.current != 1 || m.sqlBuffer != other || m.activePanel != panelQuery || !m.production || m.cancelQuery != nil || origin.picker != nil {
		t.Fatal("wrong tab or buffer")
	}
}

func TestGlobalSearchSavedWork(t *testing.T) {
	m, drive, _ := reportApp(t, "SELECT id, 'report-private' AS status FROM orders")
	m.profileName, m.production = "warehouse", true
	if err := json.Unmarshal([]byte(`[{"name":"warehouse","env":"DEMO","production":true,"required_report_masks":{"orders":["status"]}}]`), &m.cfg.Connections); err != nil {
		t.Fatal(err)
	}
	if err := config.Save(m.cfg); err != nil {
		t.Fatal(err)
	}
	store, ok := m.bookmarkStore()
	e := bookmark.Entry{Name: "Orders", Folder: "Europe", Description: "private description", SQL: "SELECT 'private-bookmark'"}
	if !ok || store.Save(t.Context(), e) != nil {
		t.Fatal("save bookmark")
	}
	key := bookmarkKeys(m, drive)
	key(controlKey('b'), "/", "orders")
	frame := checkFrame(t, m, 110, 30)
	for _, want := range []string{"[query]", "[table]", "[report]", "Orders", "Europe", "warehouse"} {
		if !strings.Contains(frame, want) || strings.Contains(frame, "private") {
			t.Fatal(frame)
		}
	}
	key(controlKey('u'), "query:orders", tea.KeyEnter)
	if m.dialog == nil || m.dialog.bookmark == nil || m.dialog.bookmark.entry.SQL != e.SQL || m.cancelQuery != nil {
		t.Fatal("missing bookmark review")
	}
	key(tea.KeyEscape, controlKey('b'), "/", "report:orders", tea.KeyEnter)
	if m.dialog == nil || m.dialog.report == nil || m.dialog.report.stage != editingReport || !slices.Equal(m.dialog.report.required, []string{"status"}) || !m.dialog.report.target.production {
		t.Fatal("lost required report masks or guard")
	}
}

type pendingDescription struct {
	db.Backend
	started chan context.Context
}

func (b pendingDescription) DescribeTable(ctx context.Context, _, _ string) ([]db.ColumnInfo, error) {
	b.started <- ctx
	<-ctx.Done()
	return []db.ColumnInfo{{Name: "late"}}, nil
}

func TestGlobalSearchCancelsLiveLookup(t *testing.T) {
	m, drive := plainApp(t, &config.Config{}, db.DemoDSN)
	m.discardCatalog()
	started := make(chan context.Context)
	m.metadata().Backend = pendingDescription{started: started}
	key := bookmarkKeys(m, drive)
	key(controlKey('b'), "/", "column:")
	cmd := step(m, controlKey('l'))
	done := make(chan tea.Msg, 1)
	go func() { done <- cmd() }()
	select {
	case <-done:
		t.Fatal("explicit load did not request a descriptor")
	case ctx := <-started:
		key(controlKey('u'), "table:orders")
		if ctx.Err() != context.Canceled {
			t.Fatal("editing the term left the lookup running")
		}
	}
	drive(step(m, <-done))
	checkCues(t, m, panelMain, "> [table] orders")
	if m.running&searchWork != 0 {
		t.Fatal("left search busy")
	}
}
