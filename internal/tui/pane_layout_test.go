package tui

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/tui/components/queryeditor"
)

func paneTestKeys(t *testing.T, m *Model) func(...tea.Msg) {
	t.Helper()
	return bookmarkKeys(m, func(cmd tea.Cmd) {
		t.Helper()
		if cmd != nil {
			t.Fatal("layout interaction scheduled work")
		}
	})
}

func openPaneTestManager(t *testing.T, m *Model) *paneManager {
	t.Helper()
	paneTestKeys(t, m)(controlKey('k'), tea.PasteMsg{Content: "Pane layouts"}, tea.KeyEnter)
	if m.dialog == nil || m.dialog.panes == nil || m.picker != nil {
		t.Fatal("pane layout manager unavailable", ansi.Strip(m.View().Content))
	}
	return m.dialog.panes
}

func TestPaneLayoutsClientScope(t *testing.T) {
	cfg, session := sessionFixture(t)
	cfg.RememberPanes = true
	cfg.Clients = []config.Client{{Name: "North", Profiles: []string{"warehouse"}}, {Name: "South", Profiles: []string{"local"}}}
	newTab := func(i int) *Model {
		m := newModel(cfg)
		m.reducedMotion = true
		m.addWorkspaceFor("same-private-target", nil, &cfg.Connections[i])
		t.Cleanup(m.Close)
		step(&m, tea.WindowSizeMsg{Width: 120, Height: 36})
		return &m
	}
	north, south := newTab(0), newTab(1)
	north.queryeditor.SetQuery("SELECT 'private-draft'")
	north.path = "private-file.sql"
	north.queryeditor, _ = north.queryeditor.Update(queryeditor.QueryResultMsg{Query: "private-sql", Result: &db.QueryResult{Columns: []string{"private-column"}, Rows: [][]string{{"private-row"}}}})
	northKey := paneTestKeys(t, north)
	northKey(":", controlKey('o'))
	north.customWidth, north.customHeight = 24, 17
	north.snapLayout()
	p := openPaneTestManager(t, north)
	northKey("oeis", tea.PasteMsg{Content: "分析"}, tea.KeyEnter, tea.KeyEscape)
	if len(p.layouts) != 1 || p.layouts[0].Explorer != 0.2 || p.layouts[0].SQL != 0.5 || !p.layouts[0].Beside || !p.layouts[0].HideInspector {
		t.Fatal("lost North pane preferences", p)
	}
	first, err := north.paneLayoutPath()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(first)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"private", "North", "warehouse", "SESSION_FIXTURE", "SELECT", "password", "client", "profile", "target"} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("stored %q", secret)
		}
	}
	if runtime.GOOS != "windows" {
		for path, want := range map[string]os.FileMode{first: 0600, filepath.Dir(first): 0700} {
			if info, err := os.Stat(path); err != nil || info.Mode().Perm() != want {
				t.Fatal("unsafe layout permissions", err)
			}
		}
	}
	for _, file := range []string{session, filepath.Join(filepath.Dir(session), "layouts"), filepath.Join(filepath.Dir(session), "config.json")} {
		if _, err := os.Stat(file); !os.IsNotExist(err) {
			t.Fatal("layout persistence touched another store")
		}
	}
	if p := openPaneTestManager(t, south); len(p.layouts) != 0 {
		t.Fatal("South saw North layouts")
	}
	southKey := paneTestKeys(t, south)
	southKey("s分析", tea.KeyEnter, tea.KeyEscape)
	second, _ := south.paneLayoutPath()
	if first == second {
		t.Fatal("identical targets merged clients")
	}
	southKey(":")
	openPaneTestManager(t, south)
	southKey(tea.KeyEnter)
	if south.panes.Beside || !south.showQuery || south.activePanel != panelQuery {
		t.Fatal("hidden SQL stole focus or applied North orientation")
	}
	reopened := newTab(0)
	if reopened.panes.Beside || reopened.showQuery {
		t.Fatal("implicitly applied a layout at startup")
	}
	openPaneTestManager(t, reopened)
	key := paneTestKeys(t, reopened)
	key(tea.KeyEnter)
	if !reopened.panes.Beside || reopened.activePanel != panelSidebar || reopened.leftWidth() != 24 || reopened.queryHeight != 17 ||
		reopened.queryeditor.SQL() != "" || reopened.queryeditor.Results() != nil || reopened.profileName != "warehouse" || reopened.dsn != "same-private-target" {
		t.Fatal("restored more than geometry or lost the active target")
	}
	p = openPaneTestManager(t, reopened)
	key("s分析", tea.KeyEnter)
	if p.note != "Name already used" || len(p.layouts) != 1 {
		t.Fatal("duplicate overwrote a preset")
	}
	key(tea.KeyEscape, "r", tea.PasteMsg{Content: "Cafe\u0301👩‍💻"}, tea.KeyBackspace, tea.KeyEnter, "d", tea.KeyEscape, tea.KeyEscape)
	p = openPaneTestManager(t, reopened)
	if len(p.layouts) != 1 || p.layouts[0].Name != "Cafe\u0301" {
		t.Fatal("rename or cancellation lost a grapheme")
	}
	key("d", controlKey('y'), tea.KeyEscape)
	if _, err := os.Stat(first); !os.IsNotExist(err) {
		t.Fatal("last removal left a snapshot")
	}
	if got, err := south.readPaneLayouts(second); err != nil || len(got) != 1 || got[0].Name != "分析" {
		t.Fatal("North changed South layouts")
	}
	cfg.Clients[0].Name = "New owner"
	if _, err := north.paneLayoutPath(); err == nil {
		t.Fatal("pinned tab adopted another client's layouts")
	}
}

func TestPaneLayoutsFrames(t *testing.T) {
	m, drive := plainApp(t, &config.Config{RememberLayouts: true}, db.DemoDSN)
	key := bookmarkKeys(m, drive)
	m.production = true
	key(":", controlKey('o'), tea.KeyDown, tea.KeyRight)
	data, row, col := m.queryeditor.SelectedCell()
	m.customWidth, m.customHeight = 24, 12
	checkFrame(t, m, 96, 24)
	m.relatedPreview = true
	p := openPaneTestManager(t, m)
	action := paneTestKeys(t, m)
	action("oeis", tea.PasteMsg{Content: "東京"}, tea.KeyEnter)
	if len(p.layouts) != 1 || p.layouts[0].EditorPercent != 30 {
		t.Fatal("did not save a local preset")
	}
	snapshot := func(w, h int, name string) {
		t.Helper()
		size := tea.WindowSizeMsg{Width: w, Height: h}
		action(size)
		checkLayoutSnapshot(t, filepath.Join("testdata", "layout", name+".golden"), size, m.View().Content)
	}
	snapshot(32, 12, "32x12-pane-layouts")
	action("0")
	if m.panes != (paneSettings{}) || m.activePanel != panelQuery || !m.queryeditor.Browsing() {
		t.Fatal("reset lost result focus")
	}
	openPaneTestManager(t, m)
	action(tea.KeyEnter)
	if m.leftWidth() != 0 || m.activeGridWidth() != 31 || m.inspectorHeight() != 0 {
		t.Fatal("minimum size did not stack")
	}
	snapshot(96, 24, "96x24-pane-beside")
	before := ansi.Strip(m.View().Content)
	if !m.queryeditor.Browsing() || !strings.Contains(before, "> Results") || !strings.Contains(before, "PROD") || m.leftWidth() != 24 || m.queryHeight != 12 ||
		m.activeGridWidth() != 38 || m.inspectorHeight() != 0 {
		t.Fatal("lost side-by-side geometry", before)
	}
	for _, size := range []tea.WindowSizeMsg{{Width: 192, Height: 46}, {Width: 68, Height: 21}, {Width: 67, Height: 20}, {Width: 32, Height: 12}, {Width: 96, Height: 24}} {
		action(size)
		layoutRows(t, size, m.View().Content)
		if size.Width == 192 && (m.leftWidth() != 48 || m.queryHeight != 24) {
			t.Fatal("did not scale proportions")
		}
	}
	if result, r, c := m.queryeditor.SelectedCell(); result != data || r != row || c != col || ansi.Strip(m.View().Content) != before {
		t.Fatal("resize changed selection or geometry")
	}
	if path, err := config.Path(); err != nil {
		t.Fatal(err)
	} else if _, err := os.Stat(filepath.Join(filepath.Dir(path), "pane-layouts")); !os.IsNotExist(err) {
		t.Fatal("column preferences opted into pane persistence")
	}
	m.relatedPreview = false
	m.addWorkspace("another-local")
	if p := openPaneTestManager(t, m); len(p.layouts) != 1 {
		t.Fatal("missing local fallback")
	}
	action(tea.KeyEnter)
	if !m.panes.Beside || m.queryeditor.Results() != nil || m.queryeditor.SQL() != "" || m.activePanel != panelSidebar {
		t.Fatal("local preset copied connection state")
	}
}

func TestPaneLayoutsInvalidAndReadOnly(t *testing.T) {
	cfg, session := sessionFixture(t)
	cfg.RememberPanes = true
	m := newModel(cfg)
	m.addWorkspace("synthetic")
	t.Cleanup(m.Close)
	step(&m, tea.WindowSizeMsg{Width: 80, Height: 24})
	path, err := m.paneLayoutPath()
	if err != nil {
		t.Fatal(err)
	}
	original := []paneLayout{m.capturePanes("first")}
	if err = m.writePaneLayouts(nil, original); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{
		"{", string(raw) + "{}",
		strings.Replace(string(raw), `"version":1`, `"version":2`, 1),
		strings.Replace(string(raw), `"version":1`, `"query":"SELECT 1","version":1`, 1),
		strings.Replace(string(raw), `"split_fraction":0.5`, `"split_fraction":-1`, 1),
		strings.Replace(string(raw), `"editor_percent":0`, `"editor_percent":101`, 1),
		strings.Replace(string(raw), `"explorer_fraction":0.25`, `"explorer_fraction":1`, 1),
		strings.Repeat(" ", maxPaneBytes) + string(raw),
	} {
		if err := os.WriteFile(path, []byte(bad), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := m.readPaneLayouts(path); err == nil || m.writePaneLayouts(nil, original) == nil {
			t.Fatal("accepted invalid pane settings")
		}
		if data, err := os.ReadFile(path); err != nil || string(data) != bad {
			t.Fatal("damaged unreadable settings")
		}
	}
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if validPaneLayouts(append(slices.Clone(original), original...)) || m.writePaneLayouts(nil, original) == nil {
		t.Fatal("duplicate or stale update accepted")
	}
	if runtime.GOOS == "windows" {
		return
	}
	dir := filepath.Dir(session)
	if err := os.Chmod(dir, 0500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0700)
	p := openPaneTestManager(t, &m)
	key := paneTestKeys(t, &m)
	key("rsecond", tea.KeyEnter)
	if !strings.Contains(p.note, "access") || !slices.Equal(p.layouts, original) {
		t.Fatal("read-only rename changed memory or hid failure")
	}
	key(tea.KeyEscape, "d", controlKey('y'))
	if data, err := os.ReadFile(path); err != nil || string(data) != string(raw) || !strings.Contains(p.note, "access") {
		t.Fatal("removed a read-only preset")
	}
}

func TestPaneLayoutsKeepPendingSplit(t *testing.T) {
	m, drive := plainApp(t, &config.Config{}, db.DemoDSN)
	key := bookmarkKeys(m, drive)
	prefix := controlKey('b')
	checkFrame(t, m, 150, 40)
	key(prefix, "v", prefix, ">", prefix, "v", tea.KeyEscape, "b")
	if !m.split.collapsed || !m.hideExplorer || m.showQuery {
		t.Fatal("expected a collapsed hidden split")
	}
	left, right := m.sqlPanes()
	saved := m.split
	openPaneTestManager(t, m)
	key("shidden", tea.KeyEnter, "0", ":")
	if m.sqlDivider() == 0 || m.sqlBuffer != right || m.hideExplorer {
		t.Fatal("reset lost the selected pane or kept a hidden divider")
	}
	const sql = "WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<1001) SELECT i FROM n"
	run := startSQL(t, m, sql)
	next := step(m, run())
	key(prefix, "k")
	m.production = true
	openPaneTestManager(t, m)
	checkCues(t, m, panelMain, "PROD", "partial", "ctrl+x cancel")
	paneTestKeys(t, m)(tea.KeyEnter)
	if m.showQuery || m.cancelQuery == nil || m.split != saved || m.sqlBuffer != right || !m.hideExplorer {
		t.Fatal("applying hidden layout disturbed the running split")
	}
	checkCues(t, m, panelMain, "PROD", "SQL partial", "ctrl+x cancel")
	drive(next)
	checkCues(t, m, panelMain, "PROD", "SQL truncated")
	key(":", controlKey('o'))
	if !m.queryeditor.Browsing() || m.queryeditor.ResultSQL() != sql || left.queryeditor.ResultSQL() != db.DemoQuery || len(m.buffers) != 2 {
		t.Fatal("lost the original query, peer or results")
	}
	openPaneTestManager(t, m)
	paneTestKeys(t, m)(tea.KeyEnter)
	checkCues(t, m, panelQuery, "PROD", "> Results", "truncated")
}
