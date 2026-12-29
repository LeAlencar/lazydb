package tui

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/lealencar/lazydb/internal/config"
)

func TestClientIsolationInterleavedTabs(t *testing.T) {
	const northRow, southRow = "N-東京", "S-Café"
	cfg := &config.Config{}
	tenants := []struct{ name, marker string }{{"north", northRow}, {"south", southRow}}
	for _, tenant := range tenants {
		path := filepath.Join(t.TempDir(), "sales.db")
		conn, err := sql.Open("sqlite", path)
		if err != nil {
			t.Fatal(err)
		}
		_, err = conn.ExecContext(t.Context(), `CREATE TABLE orders(label TEXT);
			INSERT INTO orders VALUES (?), (?);`, tenant.marker, tenant.marker+"-2")
		if closeErr := conn.Close(); err != nil || closeErr != nil {
			t.Fatal(err, closeErr)
		}
		profile := tenant.name + "-live"
		cfg.Connections = append(cfg.Connections, config.Connection{Name: profile, Driver: "sqlite", Database: path})
		cfg.Clients = append(cfg.Clients, config.Client{
			Name: tenant.name, Profiles: []string{profile}, Aliases: config.ClientAliases{"live": profile},
		})
	}
	m, drive := plainApp(t, cfg, "")
	key := bookmarkKeys(m, drive)
	if !m.connmanager.Active() || m.pool != nil {
		t.Fatal("remembered client opened without selection")
	}
	choose := step(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	drive(step(m, choose()))
	key(":")
	north := m.workspace
	const statement = "SELECT label FROM orders ORDER BY rowid"
	runNorth := startSQL(t, m, statement)
	key(controlKey('b'), "s", "south", tea.KeyEnter, "south/live", tea.KeyEnter, ":")
	south := m.workspace
	if len(m.tabs) != 2 || north.clientName != "north" || north.profileName != "north-live" ||
		south.clientName != "south" || south.profileName != "south-live" || north.pool == south.pool {
		t.Fatal("client picker did not open distinct saved profiles")
	}
	runSouth := startSQL(t, m, statement)

	checkView := func(tab *workspace, want, forbidden string) {
		t.Helper()
		for _, size := range [][2]int{{32, 12}, {80, 24}} {
			frame := checkFrame(t, m, size[0], size[1])
			if m.workspace != tab || m.activePanel != panelQuery || m.queryeditor.SQL() != statement ||
				!strings.Contains(frame, want) || strings.Contains(frame, forbidden) {
				t.Fatalf("wrong result or focus for %s:\n%s", tab.profileName, frame)
			}
		}
	}
	// Deliver the first North batch in the background, then hold its next
	// reply until after cancellation. Both tabs have the same SQL and schema.
	nextNorth := step(m, runNorth())
	if rows, _ := m.queryeditor.SelectedResult(); m.workspace != south || rows != nil {
		t.Fatal("North's first batch appeared in South before its own rows arrived")
	}
	nextSouth := step(m, runSouth())
	if nextNorth == nil || nextSouth == nil {
		t.Fatal("expected two provisional results")
	}
	checkView(south, southRow, northRow)
	late := nextNorth()
	key(controlKey('b'), "1")
	checkView(north, northRow, southRow)
	key(controlKey('x'), controlKey('b'), "2")
	if step(m, late) != nil || north.cancelQuery != nil || north.unread || south.cancelQuery == nil {
		t.Fatal("late reply revived North or interrupted South")
	}
	checkView(south, southRow, northRow)
	key(controlKey('b'), "1")
	drive(nextSouth)
	checkView(north, "Query cancelled", southRow)
	if rows, _ := north.queryeditor.SelectedResult(); rows != nil || !south.unread {
		t.Fatal("cancelled rows survived or background completion was lost")
	}
	retry := startSQL(t, m, statement)
	key(controlKey('b'), "2")
	drive(retry)
	checkView(south, southRow, northRow)
	key(controlKey('b'), "1")
	checkView(north, northRow, southRow)
	for i, tenant := range tenants {
		tab, want := m.tabs[i], tenant.marker
		r := tab.queryeditor.Results()
		if r == nil || len(r.Rows) != 2 || r.Rows[0][0] != want || r.Rows[1][0] != want+"-2" {
			t.Fatalf("%s retained the wrong result: %+v", tab.profileName, r)
		}
	}
}
