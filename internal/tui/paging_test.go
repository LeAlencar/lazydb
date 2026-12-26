package tui

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/tui/components/sidebar"
	"github.com/lealencar/lazydb/internal/tui/components/tableview"
)

func TestBrowseWithoutCounts(t *testing.T) {
	file := filepath.Join(t.TempDir(), "keyset.db")
	if err := os.WriteFile(file, nil, 0600); err != nil {
		t.Fatal(err)
	}
	dsn := config.SQLiteDSN(file)
	conn, err := db.Open(t.Context(), dsn, false)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	exec := func(sql string) {
		t.Helper()
		if _, err := conn.ExecuteQuery(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
	}
	exec("CREATE TABLE parent(pid INTEGER PRIMARY KEY)")
	exec("INSERT INTO parent VALUES (1)")
	exec("CREATE TABLE child(pid INTEGER NOT NULL REFERENCES parent(pid), id INTEGER NOT NULL, PRIMARY KEY(pid,id))")
	exec("WITH RECURSIVE seq(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM seq WHERE i<600) INSERT INTO child SELECT 1,i FROM seq")
	m, dispatch := connectedApp(t, dsn)
	m.relatedPreview = false
	m.skipCount = true
	press := func(code rune) { dispatch(step(m, tea.KeyPressMsg{Code: code})) }
	dispatch(step(m, sidebar.TableSelectedMsg{Schema: "main", Table: "child"}))
	if m.tableview.TotalPages() != 1 {
		t.Fatal("skip_count should not start the background count")
	}
	check := func(page int, id string, more bool) {
		t.Helper()
		g, _ := m.tableview.Record()
		screen := ansi.Strip(m.View().Content)
		if m.tableview.CurrentPage() != page || g.Data == nil || len(g.Data.Rows) != tableview.PageSize || g.Data.Rows[0][1] != id || g.Data.Truncated != more || strings.Contains(screen, "600 rows") || strings.Contains(screen, "n next") != more {
			t.Fatalf("want page %d start %s more %t\n%s", page, id, more, screen)
		}
	}
	check(0, "1", true)
	press('P')
	press('=')
	press('l')
	press('n')
	check(1, "201", true)
	press('j')
	saved := m.tableview.Bookmark()
	press('o')
	exec("DELETE FROM child WHERE id=1")
	press(tea.KeyBackspace)
	check(1, "201", true)
	if !reflect.DeepEqual(m.tableview.Bookmark(), saved) {
		t.Fatal("lost the keyset bookmark")
	}
	press('n')
	check(2, "401", false)
	press('n')
	check(2, "401", false)
	press('p')
	check(1, "201", true)
	press('s')
	check(0, "2", true)
}
