package tui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/render"
)

func sqlExportApp(t *testing.T) (*Model, func(tea.Cmd), func(string)) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "source.db")
	if err := os.WriteFile(file, nil, 0600); err != nil {
		t.Fatal(err)
	}
	m, dispatch := connectedApp(t, config.Connection{Driver: "sqlite", Database: file}.DSN())
	typeText(m, ":")
	exec := func(stmt string) {
		t.Helper()
		if _, err := m.pool.ExecuteQuery(t.Context(), stmt); err != nil {
			t.Fatal(err)
		}
	}
	exec("CREATE TABLE items(id INTEGER PRIMARY KEY, label TEXT, city TEXT, hidden TEXT)")
	exec("WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<1025) INSERT INTO items SELECT i, CASE WHEN i>1 THEN 'private' END, '東京', 'omit' FROM n")
	return m, dispatch, exec
}

func reviewSQLExport(t *testing.T, m *Model, path string) {
	t.Helper()
	m.startExport("results", "json")
	step(m, tea.KeyPressMsg{Code: tea.KeyF2})
	step(m, tea.PasteMsg{Content: path})
	step(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if e := m.dialog.export; e == nil || e.step != exportReview || !e.full || m.running&exportWork != 0 {
		t.Fatal("expected an idle full SQL export review")
	}
}

func TestSQLExportReviewsOriginalResultAndStreamsAllRows(t *testing.T) {
	m, dispatch, exec := sqlExportApp(t)
	press := func(key rune) { dispatch(step(m, tea.KeyPressMsg{Code: key})) }
	const stmt = "SELECT id AS dup, label AS dup, city, hidden\nFROM items ORDER BY id;"
	const draft = "DELETE FROM items"
	m.queryeditor.SetQuery("SELECT 'unrelated';\n" + stmt)
	press(tea.KeyF6)
	original := m.queryeditor.Results()
	if original == nil || !original.Truncated || len(original.Rows) != 1000 {
		t.Fatal("expected a truncated result")
	}
	dispatch(startSQL(t, m, "SELECT 1 AS newer"))
	press(tea.KeyF8)
	step(m, controlKey('o'))
	m.columnGrid().Arrange([]render.Column{{Index: 1}, {Index: 2}, {Index: 0}, {Index: 3, Hidden: true}})
	m.queryeditor.SetQuery(draft)
	m.production, m.profileName = true, "fixture"
	m.startExport("results", "json")
	checkExportFrames(t, m, "Snapshot", "partial", "1000 rows", "F2 rerun original SQL")
	press(tea.KeyF2)
	press(tea.KeyF4)
	press(tea.KeySpace)
	press(tea.KeyEnter)
	path := filepath.Join(t.TempDir(), "顧客.json")
	step(m, tea.PasteMsg{Content: path})
	press(tea.KeyEnter)
	checkExportFrames(t, m, "PROD", "Rerun SQL", "read-only", "1 masked", "ctrl+y rerun SQL + save")
	checkFrame(t, m, 32, 12)
	press(tea.KeyEnd)
	checkExportFrames(t, m, "#1 \"dup\"")
	press(tea.KeyHome)
	lines, _, _ := m.exportList(m.dialog.export.fields())
	review := strings.Join(lines, "\n")
	if !strings.Contains(strings.Join(lines, ""), strconv.Quote(path)) {
		t.Fatal("missing wrapped destination", review)
	}
	for _, want := range []string{stmt, "fixture", m.statusbar.Connection(), "#2 [MASK] \"dup\"", "#3 \"city\""} {
		if !strings.Contains(review, want) {
			t.Fatalf("missing %q in review\n%s", want, review)
		}
	}
	for _, omit := range []string{draft, "unrelated", "newer", "#4 "} {
		if strings.Contains(review, omit) {
			t.Fatal("reviewed the wrong SQL or fields", review)
		}
	}
	for _, msg := range []tea.Msg{tea.PasteMsg{Content: "ctrl+y"}, tea.KeyPressMsg{Code: tea.KeyEnter}, tea.KeyPressMsg{Code: tea.KeyF5}} {
		dispatch(step(m, msg))
	}
	step(m, tea.WindowSizeMsg{Width: 32, Height: 11})
	dispatch(step(m, controlKey('y')))
	checkFrame(t, m, 80, 24)
	noReportFiles(t, path)
	exec("INSERT INTO items VALUES(1026, 'new private', 'São Paulo', 'omit')")
	save := step(m, controlKey('y'))
	if save == nil || m.running&exportWork == 0 {
		t.Fatal("confirmation did not schedule the rerun")
	}
	noReportFiles(t, path)
	origin := m.workspace
	m.addWorkspace("other")
	dispatch(save)
	if m.dialog != nil || !origin.unread || origin.running != 0 {
		t.Fatal("export followed the active tab")
	}
	m.activate(0)
	if m.dialog.title != "Export complete" || !strings.Contains(m.dialog.lines[0], "1026 rows (complete rerun)") {
		t.Fatal("wrong receipt", m.dialog.lines)
	}
	var got struct {
		Columns   []string
		Rows      [][]any
		Count     int `json:"row_count"`
		Truncated bool
	}
	body, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(body, &got) != nil || got.Count != 1026 || len(got.Rows) != got.Count || got.Truncated ||
		!slices.Equal(got.Columns, []string{"dup", "city", "dup"}) || strings.Contains(string(body), "private") || strings.Contains(string(body), "omit") ||
		!slices.Equal(got.Rows[0], []any{nil, "東京", "1"}) || !slices.Equal(got.Rows[1025], []any{"[REDACTED]", "São Paulo", "1026"}) {
		t.Fatal("wrong headers, values, masks, NULLs or count", err)
	}
	press(tea.KeyEscape)
	if m.queryeditor.Results() != original || m.queryeditor.SQL() != draft || m.activePanel != panelQuery || original.Rows[1][1] != "private" || !original.Truncated {
		t.Fatal("export changed the original grid, focus or edited draft")
	}
}

func TestSQLExportAllFieldsKeepsMasksAndSnapshot(t *testing.T) {
	m, dispatch, exec := sqlExportApp(t)
	dispatch(startSQL(t, m, "SELECT id AS dup, label AS dup FROM items ORDER BY id"))
	step(m, controlKey('o'))
	m.columnGrid().Arrange([]render.Column{{Index: 1}, {Index: 0, Hidden: true}})
	exec("DELETE FROM items WHERE id < 1025")
	press := func(key rune) { dispatch(step(m, tea.KeyPressMsg{Code: key})) }
	for _, full := range []bool{false, true} {
		m.startExport("results", "csv")
		press(tea.KeyF4)
		press(tea.KeySpace) // #2 is the first visible column.
		press(tea.KeyEnter)
		press(tea.KeyF3)
		if full {
			press(tea.KeyF2)
		}
		path := filepath.Join(t.TempDir(), "all.csv")
		step(m, tea.PasteMsg{Content: path})
		press(tea.KeyEnter)
		review := checkFrame(t, m, 100, 28)
		if !strings.Contains(review, "#1 [hidden]") || !strings.Contains(review, "#2 [MASK]") {
			t.Fatal("review shifted the mask", review)
		}
		dispatch(step(m, controlKey('y')))
		body, err := os.ReadFile(path)
		if err != nil || strings.Contains(string(body), "private") {
			t.Fatal("missing or unmasked export", err)
		}
		if full {
			if string(body) != "\"dup\",\"dup\"\n\"1025\",\"[REDACTED]\"\n" {
				t.Fatal("rerun lost the hidden field, source order or mask")
			}
		} else if strings.Count(string(body), "\n") != 1001 || !strings.Contains(m.dialog.lines[0], "1000 rows (partial)") {
			t.Fatal("default export did not preserve the loaded snapshot", m.dialog.lines)
		}
		press(tea.KeyEscape)
	}
}

func TestSQLExportSnapshotOnly(t *testing.T) {
	m, dispatch := demoApp(t)
	for _, sql := range []string{
		"", "INSERT INTO items VALUES (1) RETURNING id", "DELETE FROM items RETURNING id",
		"WITH d AS (DELETE FROM items RETURNING id) SELECT * FROM d", "SELECT 1; SELECT 2",
		"SELECT ?", "SELECT :value", "SELECT @p1", "SELECT $1", "SELECT {{n:int}}",
	} {
		m.queryeditor.AddBatch(sql, render.NewGrid(&db.QueryResult{Columns: []string{"id"}, Rows: [][]string{{"1"}}}), false)
		m.queryeditor.SetQuery("SELECT 'draft'")
		m.startExport("results", "csv")
		step(m, tea.KeyPressMsg{Code: tea.KeyF2})
		if m.dialog.export.full || m.dialog.export.canRead() {
			t.Fatalf("offered a rerun of %q", sql)
		}
		path := filepath.Join(t.TempDir(), "snapshot.csv")
		step(m, tea.PasteMsg{Content: path})
		step(m, tea.KeyPressMsg{Code: tea.KeyEnter})
		dispatch(step(m, controlKey('y')))
		if content, err := os.ReadFile(path); err != nil || string(content) != "\"id\"\n\"1\"\n" {
			t.Fatal("snapshot unavailable", err)
		}
		step(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	}
}

func TestSQLExportRejectsStaleReview(t *testing.T) {
	for _, change := range []string{"backend", "profile", "guard", "tab", "result", "headers"} {
		t.Run(change, func(t *testing.T) {
			m, dispatch := demoApp(t)
			typeText(m, ":")
			dispatch(startSQL(t, m, "SELECT '?' AS value"))
			path := filepath.Join(t.TempDir(), "stale.json")
			reviewSQLExport(t, m, path)
			switch change {
			case "backend":
				old := m.pool
				defer old.Close()
				var err error
				m.pool, err = db.Open(t.Context(), db.DemoDSN, true)
				if err != nil {
					t.Fatal(err)
				}
			case "profile":
				m.profileName = "changed"
			case "guard":
				m.production = true
			case "tab":
				m.cancelSession()
			case "result":
				m.queryeditor.MoveResult(-1)
			case "headers":
				m.queryeditor.Results().Columns[0] = "changed"
			}
			if step(m, controlKey('y')) != nil || m.dialog.title != "Export cancelled" || m.running&exportWork != 0 {
				t.Fatal("accepted stale review")
			}
			noReportFiles(t, path)
		})
	}
}

func TestSQLExportReadFailuresAndExistingPath(t *testing.T) {
	m, dispatch, exec := sqlExportApp(t)
	path := filepath.Join(t.TempDir(), "rows.json")
	for _, tc := range []struct{ sql, change, want string }{
		{"SELECT * FROM items", "ALTER TABLE items RENAME COLUMN label TO other", "columns changed"},
		{"SELECT CASE WHEN id=1025 THEN abs(-9223372036854775808) ELSE id END FROM items", "", "rerun failed"},
		{"SELECT * FROM items", "DROP TABLE items", "rerun failed"},
	} {
		dispatch(startSQL(t, m, tc.sql))
		reviewSQLExport(t, m, path)
		if tc.change != "" {
			exec(tc.change)
		}
		dispatch(step(m, controlKey('y')))
		if m.failed&exportWork == 0 || !strings.Contains(m.dialog.lines[0], tc.want) {
			t.Fatal("missing failure", m.dialog.lines)
		}
		noReportFiles(t, path)
		step(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	}
	if err := os.WriteFile(path, []byte("untouched"), 0600); err != nil {
		t.Fatal(err)
	}
	reviewSQLExport(t, m, path)
	dispatch(step(m, controlKey('y')))
	if body, err := os.ReadFile(path); err != nil || string(body) != "untouched" || strings.Contains(m.dialog.lines[0], "rerun failed") {
		t.Fatal("did not reserve the path before reading", err)
	}
}

func TestSQLExportProgressAndCancellation(t *testing.T) {
	m, dispatch := demoApp(t)
	typeText(m, ":")
	// Keep returning rows so the driver can observe cancellation between batches.
	dispatch(startSQL(t, m, `WITH RECURSIVE n(i) AS (
		VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<500000
	) SELECT i FROM n`))
	path := filepath.Join(t.TempDir(), "cancel.json")
	reviewSQLExport(t, m, path)
	cmds := step(m, controlKey('y'))().(tea.BatchMsg)
	done := make(chan tea.Msg, 1)
	go func() { done <- cmds[0]() }()
	progress := cmds[1]()
	next := step(m, progress)
	if next == nil || !strings.Contains(m.dialog.lines[1], "256 rows written") {
		t.Fatal("missing first batch", m.dialog.lines)
	}
	checkExportFrames(t, m, "256 rows written", "ctrl+x cancel")
	step(m, controlKey('x'))
	if step(m, progress) != nil || m.dialog.lines[0] != "Cancelling…" {
		t.Fatal("stale progress replaced cancellation")
	}
	if pending := next(); pending != nil && step(m, pending) != nil {
		t.Fatal("continued to receive updates after cancellation")
	}
	select {
	case end := <-done:
		step(m, end)
	case <-time.After(5 * time.Second):
		t.Fatal("cursor did not stop")
	}
	if m.dialog.title != "Export cancelled" || m.running&exportWork != 0 || m.failed&exportWork != 0 {
		t.Fatal("stale activity after cancellation", m.dialog.lines)
	}
	noReportFiles(t, path)
}
