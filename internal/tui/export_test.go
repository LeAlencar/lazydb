package tui

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/tui/components/sidebar"
)

func checkExportFrames(t *testing.T, m *Model, labels ...string) {
	t.Helper()
	for _, size := range [][2]int{{32, 12}, {80, 24}} {
		screen := checkFrame(t, m, size[0], size[1])
		for _, label := range labels {
			if !strings.Contains(screen, label) {
				t.Fatalf("missing %q in export\n%s", label, screen)
			}
		}
	}
}

func TestExportLastPageAndFullTable(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "source.db")
	if err := os.WriteFile(file, nil, 0600); err != nil {
		t.Fatal(err)
	}
	dsn := config.Connection{Driver: "sqlite", Database: file}.DSN()
	m, dispatch := configuredApp(t, &config.Config{SkipCount: true}, dsn)
	for _, stmt := range []string{
		"CREATE TABLE items (id INTEGER PRIMARY KEY, hidden TEXT, team TEXT, label TEXT)",
		"WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<202) INSERT INTO items SELECT i, 'private', CASE WHEN i=202 THEN 'other' ELSE 'O''Brien' END, CASE WHEN i>1 THEN 'mask me' END FROM n",
	} {
		if _, err := m.pool.ExecuteQuery(t.Context(), stmt); err != nil {
			t.Fatal(err)
		}
	}
	dispatch(step(m, sidebar.TableSelectedMsg{Schema: "main", Table: "items"}))
	dispatch(m.applyQuery(db.TableQuery{Filters: []db.Filter{{Column: "team", Value: "O'Brien"}}, Sort: "id", Desc: true}))
	press := func(code rune) { dispatch(step(m, tea.KeyPressMsg{Code: code})) }
	m.startExport("page", "json")
	checkExportFrames(t, m, "main.items", "1–200", "200 rows", "partial", "page 1")
	press(tea.KeyEscape)
	press('n')
	g := m.columnGrid()
	if g.Data.Truncated || len(g.Data.Rows) != 1 || g.Data.Rows[0][0] != "1" {
		t.Fatal("expected a final page with one row")
	}
	g.Arrange([]render.Column{{Index: 3}, {Index: 0}, {Index: 1, Hidden: true}, {Index: 2}})
	g.SetCursor(0, 2)
	before := m.tableview.Bookmark()
	loaded := g.Data
	m.queryeditor.SetQuery("DELETE FROM items")
	for _, full := range []bool{false, true} {
		m.startExport("page", "json")
		checkExportFrames(t, m, "main.items", "page 2", "201–201", "1 row", "partial", "Visible · 1 hidden")
		path := filepath.Join(dir, "page.json")
		if full {
			path = filepath.Join(dir, "full.json")
			press(tea.KeyF2)
			checkExportFrames(t, m, "Full table", "read-only", "All matching rows")
		}
		press(tea.KeyF4)
		press(tea.KeySpace)
		checkExportFrames(t, m, "[x] #4 label")
		press(tea.KeyEnter)
		step(m, tea.PasteMsg{Content: path})
		press(tea.KeyEnter)
		press(tea.KeyEnter)
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) || m.running&exportWork != 0 {
			t.Fatal("save started before confirmation", err)
		}
		if full {
			checkExportFrames(t, m, "Review JSON", "read-only", "ctrl+y read all + save")
		} else {
			checkExportFrames(t, m, "201–201", "1 row", "partial", "ctrl+y save snapshot")
		}
		screen := checkFrame(t, m, 80, 24)
		for _, label := range []string{filepath.Base(path), "#4 [MASK]", "#1 \"id\"", "#3 \"team\"", "1 filter", "Sort \"id\" DESC"} {
			if !strings.Contains(screen, label) {
				t.Fatalf("missing %q from review\n%s", label, screen)
			}
		}
		if strings.Contains(screen, "#2 ") {
			t.Fatal("review includes omitted field", screen)
		}
		if full {
			// A full read must see changes made after entering the review.
			if _, err := m.pool.ExecuteQuery(t.Context(), "UPDATE items SET label=NULL WHERE id=200"); err != nil {
				t.Fatal(err)
			}
		}
		dispatch(step(m, controlKey('y')))
		body, err := os.ReadFile(path)
		var got struct {
			Columns   []string
			Rows      [][]any
			Count     int `json:"row_count"`
			Truncated bool
		}
		if err != nil || json.Unmarshal(body, &got) != nil || !slices.Equal(got.Columns, []string{"label", "id", "team"}) || got.Truncated == full || len(got.Rows) != got.Count || strings.Contains(string(body), "private") || strings.Contains(string(body), "mask me") {
			t.Fatalf("wrong content for full=%v, err=%v", full, err)
		}
		want := 1
		if full {
			want = 201
			if len(got.Rows) != want || !slices.Equal(got.Rows[0], []any{"[REDACTED]", "201", "O'Brien"}) || got.Rows[1][0] != nil {
				t.Fatal("full read lost filter, order or mask")
			}
		}
		if got.Count != want || !slices.Equal(got.Rows[want-1], []any{nil, "1", "O'Brien"}) || !strings.Contains(m.dialog.lines[0], db.RowCountLabel(want)+" ") {
			t.Fatal("wrong count, NULL or receipt", m.dialog.lines)
		}
		press(tea.KeyEscape)
		if !reflect.DeepEqual(before, m.tableview.Bookmark()) || m.activePanel != panelMain || g.Data != loaded || loaded.Truncated || loaded.Rows[0][1] != "private" || m.queryeditor.SQL() != "DELETE FROM items" {
			t.Fatal("export changed selection, draft, grid or lookahead")
		}
	}
}

func TestExportSQLLayoutAndReview(t *testing.T) {
	m, dispatch := demoApp(t)
	typeText(m, ":")
	dispatch(startSQL(t, m, "SELECT 'first' AS dup, NULL AS n, 'last' AS dup, 'hidden-value' AS secret"))
	step(m, controlKey('o'))
	g := m.columnGrid()
	g.Arrange([]render.Column{{Index: 2}, {Index: 1}, {Index: 3, Hidden: true}, {Index: 0}})
	g.SetCursor(0, 2)
	data := g.Data
	const draft = "SELECT 'other draft'"
	m.queryeditor.SetQuery(draft) // return focus to the editor
	press := func(code rune) { dispatch(step(m, tea.KeyPressMsg{Code: code})) }
	m.startExport("results", "json")
	checkExportFrames(t, m, "SQL results", "F2 rerun original SQL", "1 row", "complete", "1 hidden")
	press(tea.KeyF2)
	checkExportFrames(t, m, "Rerun SQL", "read-only", "F2 return to snapshot")
	press(tea.KeyF2)
	checkExportFrames(t, m, "Snapshot", "1 row", "complete", "1 hidden")
	press(tea.KeyF4)
	press(tea.KeySpace)
	press(tea.KeyEnd)
	checkExportFrames(t, m, "[x] #3 dup", "> [ ] #1 dup")
	press(tea.KeyEnter)
	press(tea.KeyF3)
	press(tea.KeyF4)
	press(tea.KeyEnd)
	checkExportFrames(t, m, "[x] #3 dup", "> [ ] #4 secret")
	press(tea.KeyEnter)
	path := filepath.Join(t.TempDir(), "東京.json")
	step(m, tea.PasteMsg{Content: path})
	press(tea.KeyEnter)
	checkExportFrames(t, m, "1 hidden", "1 masked", "ctrl+y save snapshot")
	if screen := checkFrame(t, m, 80, 24); !strings.Contains(screen, "#4 [hidden]") || !strings.Contains(screen, "#3 [MASK]") {
		t.Fatal(screen)
	}
	press(tea.KeyLeft)
	press(tea.KeyF3)
	press(tea.KeyEnter)
	checkFrame(t, m, 32, 12)
	press(tea.KeyEnd)
	press(tea.KeyHome)
	for range 20 {
		if strings.Contains(checkFrame(t, m, 32, 12), "#3 [MASK]") {
			break
		}
		press(tea.KeyDown)
	}
	if screen := checkFrame(t, m, 32, 12); !strings.Contains(screen, "#3 [MASK]") {
		t.Fatal("field list unreachable", screen)
	}
	dispatch(step(m, controlKey('y')))
	body, err := os.ReadFile(path)
	if err != nil || string(body) != "{\"columns\":[\"dup\",\"n\",\"dup\"],\"row_count\":1,\"rows\":[[\"[REDACTED]\",null,\"first\"]],\"truncated\":false}\n" {
		t.Fatalf("wrong snapshot %s %v", body, err)
	}
	press(tea.KeyEscape)
	if m.queryeditor.Results() != data || data.Rows[0][2] != "last" || m.queryeditor.SQL() != draft || m.activePanel != panelQuery || m.queryeditor.Browsing() {
		t.Fatal("export replaced the SQL source or draft")
	}
}

func TestExportSnapshotOnlyAndCancel(t *testing.T) {
	m, dispatch := demoApp(t)
	press := func(code rune) { dispatch(step(m, tea.KeyPressMsg{Code: code})) }
	if !m.tableview.FilterOrders(m.demoCities, "Tokyo") {
		t.Fatal("demo filter")
	}
	m.startExport("page", "csv")
	press(tea.KeyF2)
	checkExportFrames(t, m, "local demo city filter", "1 row", "Snapshot")
	if m.dialog.export.full {
		t.Fatal("local filter would be omitted")
	}
	press(tea.KeyEscape)
	m.tableview.ClearFilter()
	for _, cancelAt := range []string{"path", "masks", "review", "writing"} {
		path := filepath.Join(t.TempDir(), "cancel.csv")
		m.startExport("page", "csv")
		press(tea.KeyF2)
		step(m, tea.PasteMsg{Content: path})
		switch cancelAt {
		case "masks":
			press(tea.KeyF4)
		case "review", "writing":
			press(tea.KeyEnter)
		}
		if cancelAt == "writing" {
			cmd := step(m, controlKey('y'))
			step(m, controlKey('x'))
			dispatch(cmd)
			if m.dialog.title != "Export cancelled" || m.running&exportWork != 0 || m.failed&exportWork != 0 {
				t.Fatal("stale activity after cancellation")
			}
		}
		press(tea.KeyEscape)
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) || m.dialog != nil || m.activePanel != panelMain {
			t.Fatal(cancelAt, err)
		}
	}
}

func TestExportTruncatedAndEmptySQL(t *testing.T) {
	m, dispatch := demoApp(t)
	typeText(m, ":")
	for _, tc := range []struct{ stmt, count, status string }{
		{"SELECT 1 WHERE 0", "0 rows", "complete"},
		{"WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<1001) SELECT i FROM n", "1000 rows", "partial"},
	} {
		dispatch(startSQL(t, m, tc.stmt))
		m.startExport("results", "html")
		checkExportFrames(t, m, "SQL results", tc.count, tc.status)
		step(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	}
}

func TestClosingTabWaitsForActiveExport(t *testing.T) {
	w := newWorkspace("", nil)
	e := &exportDraft{}
	e.writing.Lock()
	w.dialog = &dialog{mode: savingDialog, export: e}
	done := w.close()
	if w.session.Err() == nil || done == nil {
		t.Fatal("expected immediate cancellation and pending cleanup")
	}
	select {
	case <-done:
		t.Fatal("closed before file cleanup")
	default:
	}
	e.writing.Unlock()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("tab still open after file cleanup")
	}
}
