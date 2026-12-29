package tui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/sshtunnel"
)

func environmentApp(t *testing.T, sql string, from, to []string) (*Model, func(tea.Cmd), *int) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	cfg := &config.Config{ActiveConnIndex: -1}
	for i, name := range []string{"stage東京", "live"} {
		file := filepath.Join(dir, name+".db")
		if err := os.WriteFile(file, nil, 0600); err != nil {
			t.Fatal(err)
		}
		c := config.Connection{Name: name, Driver: "sqlite", Database: file, Production: i == 1}
		conn, err := db.Open(t.Context(), c.DSN(), false)
		if err != nil {
			t.Fatal(err)
		}
		for _, stmt := range [][]string{from, to}[i] {
			if _, err := conn.ExecuteQuery(t.Context(), stmt); err != nil {
				t.Fatal(err)
			}
		}
		conn.Close()
		cfg.Connections = append(cfg.Connections, c)
	}
	m, dispatch := configuredApp(t, cfg, db.DemoDSN)
	typeText(m, ":")
	m.queryeditor.SetQuery(sql)
	opens := 0
	m.open = func(ctx context.Context, dsn string, ro bool, ssh *sshtunnel.Config) (db.Backend, error) {
		if !ro {
			t.Fatal("comparison opened a writable pool")
		}
		opens++
		return db.OpenWithSSH(ctx, dsn, ro, ssh)
	}
	step(m, controlKey('k'))
	typeText(m, "environments")
	comparePress(t, m, tea.KeyEnter, tea.KeyEnter, tea.KeyEnter)
	if m.environments == nil || m.environments.step != envProfiles || opens != 0 {
		t.Fatal("expected offline profile review")
	}
	return m, dispatch, &opens
}

func environmentRead(t *testing.T, m *Model, dispatch func(tea.Cmd), key tea.KeyPressMsg) {
	t.Helper()
	cmd := step(m, key)
	if cmd == nil {
		t.Fatalf("missing read\n%s", checkFrame(t, m, 80, 24))
	}
	dispatch(cmd)
}

func TestEnvironmentSchemaAndKeyedReview(t *testing.T) {
	const sql = "SELECT id, qty, note FROM items ORDER BY id"
	m, dispatch, opens := environmentApp(t, sql, []string{"CREATE TABLE items(id INT, qty INT, note TEXT)", "INSERT INTO items VALUES (1,NULL,'private'),(2,5,'a')"}, []string{"CREATE TABLE items(id INT, qty INT NOT NULL, note TEXT)", "INSERT INTO items VALUES (1,0,'different'),(3,7,'b')"})
	origin := m.workspace
	initial := m.queryeditor.Results()
	compareScreen(t, m, 32, 12, "stage東京", "PROD live", "Independent reads")
	environmentRead(t, m, dispatch, tea.KeyPressMsg{Code: tea.KeyEnter})
	compareScreen(t, m, 100, 24, "Schema differences", "stage東京.db", "live.db", "schema", "changed column", `"items"."qty"`)
	comparePress(t, m, tea.KeyEnd, tea.KeyEnter)
	compareScreen(t, m, 80, 24, "nullable", "From  true", "To  false")
	comparePress(t, m, tea.KeyEscape, 'd', tea.KeyEnter)
	compareScreen(t, m, 80, 24, "nonempty key")
	comparePress(t, m, tea.KeyEscape)
	typeText(m, "id")
	comparePress(t, m, tea.KeyTab)
	step(m, tea.PasteMsg{Content: "note"})
	comparePress(t, m, tea.KeyEnter, tea.KeyEnter, tea.KeyF5)
	compareScreen(t, m, 80, 24, "Review SQL and keys", sql, "Keys  id", "Mask  note", "PROD live", "ctrl+y run both")
	compareScreen(t, m, 32, 12, "read SQL and keys")
	if step(m, controlKey('y')) != nil || *opens != 2 {
		t.Fatal("ran before the full review")
	}
	comparePress(t, m, tea.KeyEnd)
	compareScreen(t, m, 32, 12, "ctrl+y run both", "ORDER BY id")
	environmentRead(t, m, dispatch, controlKey('y'))
	for _, w := range []int{32, 55, 56, 120} {
		compareScreen(t, m, w, 12, "Changed", "qty", "NULL", `"0"`, "PROD live", "stage東京")
	}
	comparePress(t, m, tea.KeyDown, tea.KeyEnter)
	view := compareScreen(t, m, 80, 24, "[REDACTED]", "note")
	if strings.Contains(view, "private") || strings.Contains(view, "different") {
		t.Fatal("unmasked field", view)
	}
	comparePress(t, m, tea.KeyEscape, tea.KeyRight)
	compareScreen(t, m, 32, 12, "Removed")
	comparePress(t, m, tea.KeyRight)
	compareScreen(t, m, 32, 12, "Added")
	comparePress(t, m, tea.KeyEscape, tea.KeyEscape)
	compareScreen(t, m, 32, 12, "Choose From")
	step(m, controlKey('k'))
	if *opens != 4 || m.environments != nil || m.workspace != origin || m.activePanel != panelQuery || m.queryeditor.SQL() != sql || m.queryeditor.Results() != initial || m.queryeditor.CanCompareResults() {
		t.Fatal("comparison changed workspace state or read again")
	}
}

func TestEnvironmentErrorsAndPartial(t *testing.T) {
	const create = "CREATE TABLE items(id INT, qty TEXT)"
	for _, tc := range []struct {
		name, sql, key, want string
		from, to             []string
	}{
		{"incompatible", "SELECT * FROM items", "id", "after: missing column", []string{create}, []string{"CREATE TABLE items(id INT, other INT)"}},
		{"absent", "SELECT * FROM items", "missing", "before: key column 1 not found", []string{create}, []string{create}},
		{"duplicate", "SELECT * FROM items", "id", "after: duplicate key at rows 1 and 2", []string{create}, []string{create, "INSERT INTO items VALUES (1,'private'),(1,'private')"}},
		{"empty", "SELECT * FROM items", "id", "No differences in shown rows", []string{create}, []string{create}},
		{"truncated", "SELECT * FROM items ORDER BY id", "id", "To truncated", []string{create, "INSERT INTO items VALUES(999,'only')", "CREATE VIEW broken AS SELECT * FROM missing"}, []string{create, "WITH RECURSIVE x(n) AS (VALUES(1) UNION ALL SELECT n+1 FROM x WHERE n<201) INSERT INTO items SELECT n, 'x' FROM x"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, dispatch, _ := environmentApp(t, tc.sql, tc.from, tc.to)
			environmentRead(t, m, dispatch, tea.KeyPressMsg{Code: tea.KeyEnter})
			if tc.name == "truncated" {
				compareScreen(t, m, 80, 24, "Partial schema", "broken")
				comparePress(t, m, tea.KeyDown, tea.KeyEnter)
				compareScreen(t, m, 80, 24, "broken", "From")
				comparePress(t, m, tea.KeyEscape)
			}
			comparePress(t, m, 'd')
			typeText(m, tc.key)
			comparePress(t, m, tea.KeyEnter, tea.KeyEnd)
			environmentRead(t, m, dispatch, controlKey('y'))
			screen := compareScreen(t, m, 80, 24, tc.want)
			if strings.Contains(screen, "private") {
				t.Fatal("row in diagnostic", screen)
			}
			if tc.name == "truncated" {
				compareScreen(t, m, 32, 12, "Partial schema", "To truncated", "+ Added", "<missing>")
				comparePress(t, m, tea.KeyEnd)
				compareScreen(t, m, 32, 12, "Partial schema", "To truncated", "Before only", "<unknown>")
			}
		})
	}
}

func TestEnvironmentCancelAndTargetChange(t *testing.T) {
	m, dispatch, opens := environmentApp(t, "SELECT 1 AS id", nil, nil)
	enter := tea.KeyPressMsg{Code: tea.KeyEnter}
	m.cfg.Connections = append(m.cfg.Connections, config.Connection{Name: "alias", Driver: "sqlite", Database: m.cfg.Connections[0].Database, Production: true})
	t.Setenv("LAZYDB_ENV_REVIEW_TEST", m.cfg.Connections[1].DSN())
	m.cfg.Connections[1] = config.Connection{Name: "live", Env: "LAZYDB_ENV_REVIEW_TEST", Production: true}
	comparePress(t, m, tea.KeyEscape, tea.KeyEnter)
	environmentRead(t, m, dispatch, enter)
	compareScreen(t, m, 80, 24, "PROD stage東京")
	comparePress(t, m, 'd')
	typeText(m, "id")
	comparePress(t, m, tea.KeyEnter, tea.KeyEscape, tea.KeyEscape, tea.KeyEscape, tea.KeyDown, tea.KeyEnter, tea.KeyEnter)
	if step(m, controlKey('y')) != nil || *opens != 2 || m.environments.step != envProfiles {
		t.Fatal("profile switch reused an approval")
	}
	environmentRead(t, m, dispatch, enter)
	comparePress(t, m, 'd')
	typeText(m, "id")
	comparePress(t, m, tea.KeyEnter, tea.KeyEnd)
	read := step(m, controlKey('y'))
	if read == nil {
		t.Fatal("expected a pending read")
	}
	comparePress(t, m, tea.KeyEscape)
	m.openEnvironment()
	dispatch(read)
	if *opens != 4 || m.environments.step != envFrom || m.environments.detail != nil {
		t.Fatal("cancelled read reached a new comparison")
	}
	comparePress(t, m, tea.KeyEnter, tea.KeyEnter)
	environmentRead(t, m, dispatch, enter)
	comparePress(t, m, 'd')
	typeText(m, "id")
	comparePress(t, m, tea.KeyEnter, tea.KeyEnd)
	t.Setenv("LAZYDB_ENV_REVIEW_TEST", db.DemoDSN)
	environmentRead(t, m, dispatch, controlKey('y'))
	compareScreen(t, m, 80, 24, "To: target changed")
	if *opens != 6 {
		t.Fatal("a query ran before validating both destinations")
	}
}

func TestEnvironmentRejectWriteAndPrivateErrors(t *testing.T) {
	m, dispatch, opens := environmentApp(t, "SELECT 1; DELETE FROM items", nil, nil)
	environmentRead(t, m, dispatch, tea.KeyPressMsg{Code: tea.KeyEnter})
	comparePress(t, m, 'd')
	compareScreen(t, m, 80, 24, "one read-only SELECT")
	if step(m, controlKey('y')) != nil || *opens != 2 {
		t.Fatal("write allowed")
	}
	comparePress(t, m, tea.KeyEscape, tea.KeyEscape, tea.KeyEnter, tea.KeyEnter)
	m.open = func(context.Context, string, bool, *sshtunnel.Config) (db.Backend, error) {
		return nil, errors.New("private details")
	}
	environmentRead(t, m, dispatch, tea.KeyPressMsg{Code: tea.KeyEnter})
	if strings.Contains(compareScreen(t, m, 80, 24, "From: cannot open profile"), "private") {
		t.Fatal("driver error disclosed")
	}
}
