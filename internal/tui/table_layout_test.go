package tui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/tui/components/queryeditor"
	"github.com/lealencar/lazydb/internal/tui/components/sidebar"
)

func openInventory(t *testing.T, cfg *config.Config, dsn string) (*Model, func(tea.Cmd)) {
	t.Helper()
	m, dispatch := configuredApp(t, cfg, dsn)
	dispatch(step(m, sidebar.TableSelectedMsg{Schema: "main", Table: "Inventory"}))
	if !m.tableview.DataActive() {
		t.Fatal("no inventory grid")
	}
	return m, dispatch
}

func arrangeInventory(t *testing.T, m *Model) []render.Column {
	t.Helper()
	press := func(k rune) { step(m, tea.KeyPressMsg{Code: k}) }
	typeText(m, "l")
	typeText(m, m.cfg.BrowserKeys()["pin"])
	press(tea.KeyF7)
	press(tea.KeyHome)
	press(tea.KeySpace)
	press(tea.KeyEnd)
	step(m, tea.KeyPressMsg{Code: tea.KeyLeft, Mod: tea.ModShift})
	step(m, controlKey(tea.KeyLeft))
	press(tea.KeyEnter)
	order := m.columnGrid().ColumnOrder()
	if order[0].Index != 2 || order[0].Width == 0 || !order[1].Hidden || m.tableview.Bookmark().Pin != "Kind" {
		t.Fatalf("wrong picker layout %+v", order)
	}
	return order
}

func TestRememberLayoutRoundTripAndReset(t *testing.T) {
	cfg, path := sessionFixture(t)
	cfg.Session = config.Session{}
	cfg.RememberLayouts = true
	cfg.Keybindings = map[string]string{"pin": "!"}
	m, dispatch := openInventory(t, cfg, "")
	dir := filepath.Join(filepath.Dir(path), "layouts")
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("opening a table saved a layout")
	}
	m.queryeditor.SetQuery("SELECT 'private-draft'")
	dispatch(m.addFilter(db.Filter{Column: "Note", Value: "private-row", UserInput: true}))
	order := arrangeInventory(t, m)
	store, err := m.tableLayoutStore()
	if err != nil {
		t.Fatal(err)
	}
	snapshot := func() string {
		t.Helper()
		data, err := os.ReadFile(store.path)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	raw := snapshot()
	for _, token := range []string{"SELECT", "private", "warehouse", "Inventory", "Kind", "SESSION_FIXTURE", "blue"} {
		if strings.Contains(raw, token) {
			t.Fatalf("layout contains %q", token)
		}
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("layout opt-in wrote a workspace session")
	}
	// A result with the same headers belongs to the SQL editor alone.
	typeText(m, ":")
	result := &db.QueryResult{Columns: []string{"ID", "Kind", "Note"}, Rows: [][]string{{"private-id", "x", "y"}}}
	m.queryeditor, _ = m.queryeditor.Update(queryeditor.QueryResultMsg{Result: result})
	step(m, controlKey('o'))
	step(m, tea.KeyPressMsg{Code: tea.KeyF7})
	step(m, tea.KeyPressMsg{Code: tea.KeyRight, Mod: tea.ModShift})
	step(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.columnGrid().ColumnOrder()[0].Width == 0 || snapshot() != raw {
		t.Fatal("SQL layout missing or published as table layout")
	}

	next, drive := openInventory(t, cfg, "")
	g := next.columnGrid()
	if !slices.Equal(g.ColumnOrder(), order) || g.Pinned() != 1 || next.tableview.Bookmark().Column != 1 || next.tableview.Bookmark().Query.Active() {
		t.Fatalf("wrong default after restart: %v %+v", g.ColumnOrder(), next.tableview.Bookmark())
	}
	typeText(next, "l")
	if got, _ := g.Selected(); got != "private-row" {
		t.Fatalf("navigation did not reach original value %q", got)
	}
	drive(step(next, tea.KeyPressMsg{Code: 's'}))
	if !slices.Equal(next.columnGrid().ColumnOrder(), order) || next.tableview.Bookmark().Query.Sort != "Note" {
		t.Fatal("sort changed layout or addressed the wrong field")
	}
	step(next, tea.KeyPressMsg{Code: tea.KeyF7})
	step(next, controlKey('r'))
	step(next, tea.KeyPressMsg{Code: tea.KeyEscape})
	if snapshot() != raw || !slices.Equal(next.columnGrid().ColumnOrder(), order) {
		t.Fatal("cancel published the draft")
	}
	step(next, controlKey('k'))
	typeText(next, "reset table column layout")
	step(next, tea.KeyPressMsg{Code: tea.KeyEnter})
	if _, err := os.Stat(store.path); !os.IsNotExist(err) || next.columnGrid().Projection() != nil || next.columnGrid().Pinned() != -1 || next.tableview.Bookmark().Query.Sort != "Note" {
		t.Fatal("reset failed to forget just the layout")
	}
	last, _ := openInventory(t, cfg, "")
	if last.columnGrid().Projection() != nil || last.columnGrid().Pinned() != -1 {
		t.Fatal("restart resurrected reset layout")
	}
}

func TestRememberLayoutIsolationAndDrift(t *testing.T) {
	cfg, _ := sessionFixture(t)
	cfg.Session = config.Session{}
	cfg.RememberLayouts = true
	m, dispatch := openInventory(t, cfg, "")
	order := arrangeInventory(t, m)
	// Ensure a duplicate tab can hide a pin without changing the live tab.
	dispatch(m.openConnection(m.dsn, m.ssh))
	dispatch(step(m, sidebar.TableSelectedMsg{Schema: "main", Table: "Inventory"}))
	step(m, tea.KeyPressMsg{Code: tea.KeyF7})
	step(m, tea.KeyPressMsg{Code: tea.KeySpace})
	step(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.columnGrid().ColumnCount() != 1 || m.columnGrid().Pinned() != 1 {
		t.Fatal("failed to suspend pin")
	}
	reopened, _ := openInventory(t, cfg, "")
	if reopened.columnGrid().ColumnCount() != 1 || reopened.tableview.Bookmark().Column != 2 || reopened.columnGrid().Pinned() != 1 {
		t.Fatal("restore revealed or selected a hidden pin")
	}

	m.activate(0)
	dispatch(m.refreshTable())
	if !slices.Equal(m.columnGrid().ColumnOrder(), order) || m.tableview.Bookmark().Column != 2 {
		t.Fatal("duplicate tab overwrote live layout")
	}
	for _, stmt := range []string{"CREATE TABLE Other (ID INTEGER, Kind TEXT, Note TEXT)", "INSERT INTO Other VALUES (1, 'x', 'y')"} {
		if _, err := m.pool.ExecuteQuery(t.Context(), stmt); err != nil {
			t.Fatal(err)
		}
	}
	dispatch(step(m, sidebar.TableSelectedMsg{Schema: "main", Table: "Other"}))
	if m.columnGrid().Projection() != nil || m.columnGrid().Pinned() >= 0 {
		t.Fatal("layout leaked into a different table")
	}
	dispatch(step(m, tea.KeyPressMsg{Code: tea.KeyBackspace}))
	if !slices.Equal(m.columnGrid().ColumnOrder(), order) || m.tableview.Bookmark().Column != 2 {
		t.Fatal("back navigation did not retain its own projection")
	}

	other := *cfg
	other.ActiveConnIndex = 1
	disabled := *cfg
	disabled.RememberLayouts = false
	for _, source := range []struct {
		cfg *config.Config
		dsn string
	}{
		{&other, ""}, {cfg, cfg.Connections[0].DSN()}, {&disabled, ""},
	} {
		app, _ := openInventory(t, source.cfg, source.dsn)
		if app.columnGrid().Projection() != nil || app.columnGrid().Pinned() >= 0 {
			t.Fatal("other profile, explicit target or opt-out inherited a layout")
		}
		app.resetTableLayout()
	}
	if _, err := m.pool.ExecuteQuery(t.Context(), "ALTER TABLE Inventory ADD COLUMN NewField TEXT"); err != nil {
		t.Fatal(err)
	}
	dispatch(m.refreshTable())
	got := m.columnGrid().ColumnOrder()
	if len(got) != 4 || !slices.Equal(got[:3], order) || got[3] != (render.Column{Index: 3}) || m.tableview.Bookmark().Column != 2 {
		t.Fatalf("refresh lost the tab's own layout on schema change: %+v", got)
	}
	if _, err := m.pool.ExecuteQuery(t.Context(), "ALTER TABLE Inventory DROP COLUMN Kind"); err != nil {
		t.Fatal(err)
	}
	browser, _ := openInventory(t, cfg, "")
	want := []render.Column{{Index: 1, Width: order[0].Width}, {Index: 0, Hidden: true}, {Index: 2}}
	if g := browser.columnGrid(); !slices.Equal(g.ColumnOrder(), want) || g.Pinned() != -1 || browser.tableview.Bookmark().Column != 1 {
		t.Fatalf("catalog drift restored stale indexes or pin: %v", g.ColumnOrder())
	}
}

func TestRememberLayoutLegacySessionPins(t *testing.T) {
	cfg, path := sessionFixture(t)
	m, dispatch := startSession(t, cfg)
	// Save a session from before layout persistence, with two views of the
	// same table. The second tab intentionally has no pin.
	typeText(m, "P")
	dispatch(m.openConnection(m.dsn, m.ssh))
	dispatch(step(m, sidebar.TableSelectedMsg{Schema: "main", Table: "Inventory"}))
	before := saveAndRead(t, m, path)
	if _, err := os.Stat(filepath.Join(filepath.Dir(path), "layouts")); !os.IsNotExist(err) {
		t.Fatal("session opt-in implied layout consent")
	}
	standalone := *cfg
	standalone.Session = config.Session{}
	standalone.RememberLayouts = true
	fresh, _ := openInventory(t, &standalone, "")
	order := arrangeInventory(t, fresh)
	cfg.RememberLayouts = true
	next, drive := configuredApp(t, cfg, "")
	drive(step(next, controlKey('y')))
	if len(next.tabs) != 2 {
		t.Fatal("did not restore both tabs")
	}
	for i, pin := range []int{0, -1} {
		g, _ := next.tabs[i].tableview.Record()
		if g.Pinned() != pin || !slices.Equal(g.ColumnOrder(), order) || g.ColumnPosition(0) != -1 || g.ColumnPosition(next.tabs[i].tableview.Bookmark().Column) < 0 {
			t.Fatalf("session pin/hidden cursor precedence for tab %d: %v %d", i, g.ColumnOrder(), g.Pinned())
		}
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != before {
		t.Fatal("layout preference rewrote legacy session")
	}
}

func TestRememberLayoutPalettePinAndMissingColumn(t *testing.T) {
	cfg, _ := sessionFixture(t)
	cfg.Session = config.Session{}
	cfg.RememberLayouts = true
	m, _ := openInventory(t, cfg, "")
	typeText(m, "l")
	step(m, controlKey('k'))
	typeText(m, "pin or unpin column")
	step(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	next, drive := openInventory(t, cfg, "")
	if g := next.columnGrid(); g.Pinned() != 1 || g.Projection() != nil {
		t.Fatal("palette pin did not persist independently of column changes")
	}
	if _, err := next.pool.ExecuteQuery(t.Context(), "ALTER TABLE Inventory DROP COLUMN Kind"); err != nil {
		t.Fatal(err)
	}
	drive(next.refreshTable())
	if next.tableview.Bookmark().Pin != "" || next.columnGrid().Pinned() >= 0 {
		t.Fatal("retained a missing pin after refresh")
	}
}
