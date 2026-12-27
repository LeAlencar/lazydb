package tui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/theme"
	"github.com/lealencar/lazydb/internal/tui/components/sidebar"
)

func checkFrame(t *testing.T, m *Model, w, h int) string {
	t.Helper()
	step(m, tea.WindowSizeMsg{Width: w, Height: h})
	view := ansi.Strip(m.View().Content)
	lines := strings.Split(view, "\n")
	if len(lines) != h {
		t.Fatalf("want %d rows, got %d\n%s", h, len(lines), view)
	}
	for i, line := range lines {
		if ansi.StringWidth(line) > w {
			t.Fatalf("line %d exceeds %d cells: %q", i, w, line)
		}
	}
	return view
}

func TestProductionAndEdit(t *testing.T) {
	file := filepath.Join(t.TempDir(), "write.db")
	if err := os.WriteFile(file, nil, 0600); err != nil {
		t.Fatal(err)
	}
	c := config.Connection{Driver: "sqlite", Database: file, Name: "fixture", Production: true}
	conn, err := db.Open(t.Context(), c.DSN(), false)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	for _, stmt := range []string{"CREATE TABLE tab(id INTEGER PRIMARY KEY, val TEXT)", "INSERT INTO tab VALUES(1,'before'),(2,'unchanged')"} {
		if _, err := conn.ExecuteQuery(t.Context(), stmt); err != nil {
			t.Fatal(err)
		}
	}
	m, dispatch := plainApp(t, &config.Config{Connections: []config.Connection{c}}, c.DSN())
	press := func(r rune) { dispatch(step(m, tea.KeyPressMsg{Code: r})) }
	value := func(want string, null bool) {
		t.Helper()
		res, err := conn.ReadQuery(t.Context(), "SELECT val FROM tab ORDER BY id", 10)
		if err != nil || len(res.Rows) != 2 || res.Rows[0][0] != want || res.IsNull(0, 0) != null || res.Rows[1][0] != "unchanged" {
			t.Fatalf("unexpected table %+v, %v", res, err)
		}
	}
	dispatch(step(m, sidebar.TableSelectedMsg{Schema: "main", Table: "tab"}))
	typeText(m, "le東京")
	if m.dialog == nil || m.dialog.mode != valueDialog {
		t.Fatal("missing editor")
	}
	checkCues(t, m, panelMain, "PROD Edit cell", "NULL", "enter preview", "esc cancel")
	press(tea.KeyEnter)
	checkCues(t, m, panelMain, "PROD Commit one change?", "ctrl+y save", "esc cancel")
	for _, size := range [][2]int{{32, 12}, {51, 17}, {90, 34}} {
		if !strings.Contains(checkFrame(t, m, size[0], size[1]), "PROD") {
			t.Fatal("production target is not marked")
		}
	}
	screen := ansi.Strip(m.View().Content)
	if !strings.Contains(screen, "After") || !strings.Contains(screen, "東京") || !strings.Contains(screen, "Before") {
		t.Fatal(screen)
	}
	press(tea.KeyEnter)
	value("before", false)
	press(tea.KeyEscape)
	value("before", false)
	typeText(m, "e東京")
	press(tea.KeyEnter)
	dispatch(step(m, controlKey('y')))
	value("東京", false)
	typeText(m, "e")
	dispatch(step(m, controlKey('n')))
	dispatch(step(m, controlKey('y')))
	value("", true)
	typeText(m, ":")
	sql := "UPDATE tab SET val='confirmed' WHERE id=1"
	m.queryeditor.SetQuery(sql)
	press(tea.KeyF5)
	if m.dialog == nil || m.dialog.mode != runDialog || !strings.Contains(ansi.Strip(m.View().Content), sql) {
		t.Fatal("production guard missing")
	}
	dispatch(step(m, tea.PasteMsg{Content: "ctrl+y"}))
	press(tea.KeyEnter)
	value("", true)
	press(tea.KeyEscape)
	if m.queryeditor.SQL() != sql || m.dialog != nil {
		t.Fatal("cancel lost draft")
	}
	press(tea.KeyF5)
	dispatch(step(m, controlKey('y')))
	value("confirmed", false)
}

func TestProductionPromptKeepsOrigin(t *testing.T) {
	m, dispatch := demoApp(t)
	m.production = true
	typeText(m, ":")
	m.queryeditor.SetQuery("SELECT 'only origin'")
	cmd := step(m, tea.KeyPressMsg{Code: tea.KeyF5})
	origin := m.workspace
	step(m, controlKey('b'))
	typeText(m, "c")
	dispatch(cmd)
	if m.workspace == origin || origin.dialog == nil || m.dialog != nil || origin.cancelQuery != nil {
		t.Fatal("approval moved to another tab")
	}
	step(m, controlKey('y'))
	if origin.cancelQuery != nil || origin.dialog == nil {
		t.Fatal("approved another workspace")
	}
}

func TestHistoryFavoritesAndDraft(t *testing.T) {
	for _, name := range []string{"HOME", "XDG_CONFIG_HOME", "APPDATA"} {
		t.Setenv(name, t.TempDir())
	}
	cfg := &config.Config{History: true}
	m, dispatch := configuredApp(t, cfg, db.DemoDSN)
	typeText(m, ":")
	query := "SELECT '東京' AS hello"
	m.queryeditor.SetQuery(query)
	dispatch(step(m, tea.KeyPressMsg{Code: tea.KeyF5}))
	m.queryeditor.SetQuery("draft")
	dispatch(step(m, tea.KeyPressMsg{Code: tea.KeyF3}))
	typeText(m, "hlo")
	if m.picker == nil || len(m.matches()) != 1 || m.matches()[0].value != query {
		t.Fatal("missing fuzzy match")
	}
	dispatch(step(m, controlKey('s')))
	dispatch(step(m, tea.KeyPressMsg{Code: tea.KeyEscape}))
	if m.queryeditor.SQL() != "draft" {
		t.Fatal("search changed draft")
	}
	m, dispatch = configuredApp(t, cfg, db.DemoDSN)
	dispatch(step(m, tea.KeyPressMsg{Code: tea.KeyF3}))
	if len(m.matches()) != 1 || !strings.Contains(m.matches()[0].title, "★") {
		t.Fatal("favorite not saved")
	}
	dispatch(step(m, tea.KeyPressMsg{Code: tea.KeyEnter}))
	if m.queryeditor.SQL() != query || m.activePanel != panelQuery || m.cancelQuery != nil {
		t.Fatal("history selection must load without executing")
	}
	dispatch(step(m, tea.KeyPressMsg{Code: tea.KeyF3}))
	dispatch(step(m, controlKey('d')))
	if len(m.matches()) != 0 {
		t.Fatal("history item not removed")
	}
}

func TestPaletteExportsAndPlan(t *testing.T) {
	m, dispatch := demoApp(t)
	for _, source := range []string{"page", "results"} {
		for _, format := range []string{"json", "markdown", "csv", "html"} {
			var cmd tea.Cmd
			entries, _ := m.paletteSource()
			for _, e := range entries {
				if e.action == source && e.value == format {
					cmd = m.chooseEntry(e)
					break
				}
			}
			dispatch(cmd)
			if m.dialog == nil || m.dialog.mode != exportDialog {
				t.Fatal("missing export entry")
			}
			path := filepath.Join(t.TempDir(), "東京."+format)
			dispatch(step(m, tea.PasteMsg{Content: path}))
			dispatch(step(m, tea.KeyPressMsg{Code: tea.KeyEnter}))
			dispatch(step(m, controlKey('y')))
			data, err := os.ReadFile(path)
			if err != nil || len(data) == 0 || (format == "json" && !json.Valid(data)) {
				t.Fatalf("export %s %v", format, err)
			}
			if (source == "page") != strings.Contains(string(data), "paid") {
				t.Fatal("wrong export source")
			}
			dispatch(step(m, tea.KeyPressMsg{Code: tea.KeyEscape}))
		}
	}
	before := m.queryeditor.Results()
	dispatch(step(m, tea.KeyPressMsg{Code: tea.KeyF4}))
	if m.dialog == nil || m.dialog.mode != messageDialog || !strings.Contains(checkFrame(t, m, 80, 24), "SCAN") {
		t.Fatal(ansi.Strip(m.View().Content))
	}
	checkFrame(t, m, 32, 12)
	dispatch(step(m, tea.KeyPressMsg{Code: tea.KeyEscape}))
	if m.queryeditor.Results() != before || m.queryeditor.SQL() != db.DemoQuery {
		t.Fatal("explain modified editor state")
	}
}

func TestBrowserKeyOverridesAndProfiles(t *testing.T) {
	cfg := &config.Config{Keybindings: map[string]string{"sort": "w", "pin": "s"}, AppearanceProfiles: map[string]config.Appearance{"paper": {Theme: "light", SidebarWidth: 27}}}
	m, dispatch := configuredApp(t, cfg, db.DemoDSN)
	typeText(m, "s")
	if m.tableview.Bookmark().Pin != "id" || m.tableview.Bookmark().Query.Active() {
		t.Fatal("remapped pin collided with old sort key")
	}
	dispatch(step(m, tea.KeyPressMsg{Code: 'w', Text: "w"}))
	if m.tableview.Bookmark().Query.Sort != "id" {
		t.Fatal("missing custom sort")
	}
	if !strings.Contains(ansi.Strip(m.shortHelp()), "w sort") {
		t.Fatal(ansi.Strip(m.shortHelp()))
	}
	step(m, controlKey('k'))
	typeText(m, "appearance paper")
	dispatch(step(m, tea.KeyPressMsg{Code: tea.KeyEnter}))
	if m.sidebarWidth != 27 || theme.Active.Name != theme.Light {
		t.Fatal("profile not applied")
	}
	typeText(m, ":")
	m.queryeditor.SetQuery("")
	typeText(m, "wsP")
	if m.queryeditor.SQL() != "wsP" {
		t.Fatal("browser bindings consumed SQL")
	}
}
