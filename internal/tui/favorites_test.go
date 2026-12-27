package tui

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/tui/components/connmanager"
	"github.com/lealencar/lazydb/internal/tui/components/sidebar"
)

func showFavorites(m *Model, dispatch func(tea.Cmd), search string) []paletteEntry {
	step(m, controlKey('k'))
	dispatch(step(m, tea.PasteMsg{Content: "*" + search}))
	return m.matches()
}

func TestFavoritesFollowSelectedProfileAndRestart(t *testing.T) {
	cfg, path := sessionFixture(t)
	cfg.Session = config.Session{}
	m, dispatch := configuredApp(t, cfg, "")
	target := sidebar.TableSelectedMsg{Schema: "main", Table: "Inventory"}
	dispatch(step(m, target))
	save := step(m, controlKey('s'))
	// A second profile references the same file, with the same schema and
	// table. Even a delayed write must stay with the selected profile.
	dispatch(step(m, connmanager.ConnectionSelectedMsg{Conn: cfg.Connections[1]}))
	dispatch(save)
	if rows := showFavorites(m, dispatch, ""); len(rows) != 0 {
		t.Fatal("favorite leaked across profile names", rows)
	}
	step(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	step(m, controlKey('b'))
	typeText(m, "1")
	step(m, controlKey('b'))
	dispatch(step(m, tea.KeyPressMsg{Code: 'c'}))
	if rows := showFavorites(m, dispatch, "inv"); len(rows) != 1 || rows[0].table != target {
		t.Fatal("duplicate lost favorite", rows)
	}
	step(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	data, err := os.ReadFile(filepath.Join(filepath.Dir(path), "favorites.db"))
	if err != nil {
		t.Fatal(err)
	}
	for _, marker := range []string{"private-target", "private-row", "warehouse", "SESSION_FIXTURE", "sqlite:"} {
		if bytes.Contains(data, []byte(marker)) {
			t.Fatal("saved connection details or result data")
		}
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(path), "history.db")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("object favorites enabled SQL history")
	}

	cfg.Connections[0], cfg.Connections[1] = cfg.Connections[1], cfg.Connections[0]
	cfg.ActiveConnIndex = 1
	next, drive := configuredApp(t, cfg, "")
	if rows := showFavorites(next, drive, "ivt"); len(rows) != 1 || rows[0].table != target {
		t.Fatal("restart lost favorite", rows)
	}
	drive(step(next, tea.KeyPressMsg{Code: tea.KeyEnter}))
	if next.currentTable() != target || !next.tableview.DataActive() {
		t.Fatal("did not open exact table")
	}
	step(next, controlKey('k'))
	typeText(next, "remove from favorites")
	drive(step(next, tea.KeyPressMsg{Code: tea.KeyEnter}))
	if rows := showFavorites(next, drive, ""); len(rows) != 0 {
		t.Fatal("contextual removal failed", rows)
	}
}

func TestFavoritesIncludeOnlyStarredSQL(t *testing.T) {
	_, path := sessionFixture(t)
	m, dispatch := configuredApp(t, &config.Config{History: true}, db.DemoDSN)
	dispatch(step(m, controlKey('s')))
	const raw = "SELECT 'query-marker'\n AS \"東京\""
	for _, query := range []string{raw, "SELECT 2"} {
		if err := m.queries.Add(query); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.queries.Toggle(raw); err != nil {
		t.Fatal(err)
	}
	original := m.queryeditor.Results()
	if rows := showFavorites(m, dispatch, ""); len(rows) != 2 || rows[0].table.Table != "orders" || rows[1].value != raw {
		t.Fatal("missing star or included ordinary SQL", rows)
	}
	typeText(m, "qmrk")
	dispatch(step(m, tea.KeyPressMsg{Code: tea.KeyEnter}))
	if m.activePanel != panelQuery || m.queryeditor.SQL() != raw || m.queryeditor.Results() != original || m.cancelQuery != nil {
		t.Fatal("favorite SQL must restore the raw draft without running it")
	}
	showFavorites(m, dispatch, "qmrk")
	dispatch(step(m, controlKey('s')))
	rows, err := m.queries.Search("qmrk")
	if err != nil || len(rows) != 1 || rows[0].Favorite || len(m.matches()) != 0 {
		t.Fatal("removal must only clear the existing SQL star", err)
	}
	data, err := os.ReadFile(filepath.Join(filepath.Dir(path), "favorites.db"))
	if err != nil || bytes.Contains(data, []byte("query-marker")) {
		t.Fatal("duplicated SQL storage", err)
	}
}

func TestFavoritesPaletteAndCatalogActions(t *testing.T) {
	sessionFixture(t)
	m, dispatch := demoApp(t)
	step(m, controlKey('k'))
	typeText(m, "add to favorites")
	dispatch(step(m, tea.KeyPressMsg{Code: tea.KeyEnter}))
	step(m, controlKey('k'))
	dispatch(step(m, tea.PasteMsg{Content: "#pending_orders"}))
	dispatch(step(m, controlKey('s')))
	if rows := m.matches(); len(rows) == 0 || !rows[0].isView || !m.favorites.stars[rows[0].object()] {
		t.Fatal("catalog search did not star the view")
	}
	step(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if rows := showFavorites(m, dispatch, ""); len(rows) != 2 || rows[0].table.Table != "orders" || !rows[1].isView {
		t.Fatal("missing palette favorites", rows)
	}
	step(m, tea.KeyPressMsg{Code: tea.KeyDown})
	late := step(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	dispatch(step(m, tea.PasteMsg{Content: "orders"}))
	dispatch(late)
	if m.picker == nil || !m.picker.favorites || m.currentTable().Table != "orders" {
		t.Fatal("changing the search opened a superseded selection")
	}
}

type deniedCatalog struct{ db.Backend }

func (deniedCatalog) ListTables(context.Context, string) ([]db.TableInfo, error) {
	return nil, errors.New("private error")
}

func TestStaleFavoritesStayRemovable(t *testing.T) {
	cfg, _ := sessionFixture(t)
	cfg.Session = config.Session{}
	m, dispatch := configuredApp(t, cfg, "")
	step(m, controlKey('k'))
	typeText(m, "inventory")
	dispatch(step(m, controlKey('s')))
	step(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	for _, stmt := range []string{
		"ALTER TABLE Inventory RENAME TO OldInventory",
		"CREATE VIEW Inventory AS SELECT * FROM OldInventory",
	} {
		if _, err := m.pool.ExecuteQuery(t.Context(), stmt); err != nil {
			t.Fatal(err)
		}
	}
	// Do not rely on the stale Explorer cache when the name is reused.
	showFavorites(m, dispatch, "")
	enter := tea.KeyPressMsg{Code: tea.KeyEnter}
	dispatch(step(m, enter))
	if m.picker == nil || !strings.Contains(m.picker.note, "Unavailable") || m.tableview.TableName() != "" {
		t.Fatal("opened a different kind after a rename")
	}
	step(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	dispatch(step(m, tea.KeyPressMsg{Code: 'r'}))
	if rows := showFavorites(m, dispatch, ""); len(rows) != 1 || !strings.Contains(rows[0].detail, "unavailable") {
		t.Fatal("stale entry missing", rows)
	}
	m.pool = deniedCatalog{m.pool}
	dispatch(step(m, enter))
	if m.picker == nil || !strings.Contains(m.picker.note, "Unavailable") || strings.Contains(m.picker.note, "private") {
		t.Fatal("failed to handle inaccessible catalog")
	}
	dispatch(step(m, controlKey('s')))
	if len(m.matches()) != 0 || m.tableview.TableName() != "" {
		t.Fatal("could not remove stale object")
	}
}
