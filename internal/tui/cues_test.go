package tui

import (
	"strings"
	"testing"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/theme"
)

func plainApp(t *testing.T, cfg *config.Config, dsn string) (*Model, func(tea.Cmd)) {
	t.Helper()
	dir := t.TempDir()
	for _, key := range []string{"HOME", "APPDATA", "USERPROFILE", "XDG_CONFIG_HOME"} {
		t.Setenv(key, dir)
	}
	t.Setenv("NO_COLOR", "1")
	t.Cleanup(func() { theme.Configure(config.Appearance{}) })
	cfg.Appearance = config.Appearance{
		Theme: "terminal", Icons: new(false), Bold: new(false), Italic: new(false),
		ReducedMotion: true, Mouse: new(false), RelatedPreview: new(false),
	}
	return configuredApp(t, cfg, dsn)
}

// Resize the same live view, ending at minimum size for the next key.
// checkFrame strips even reverse video, bold and underline before inspection.
func checkCues(t *testing.T, m *Model, focus panel, cues ...string) {
	t.Helper()
	for _, size := range [][2]int{{80, 24}, {144, 44}, {32, 12}} {
		w, h := size[0], size[1]
		frame := checkFrame(t, m, w, h)
		if m.activePanel != focus || m.animating || !m.reducedMotion || m.mouseEnabled {
			t.Fatalf("%dx%d unexpected focus, animation or mouse mode\n%s", w, h, frame)
		}
		if !utf8.ValidString(frame) || strings.ContainsAny(frame, "›▸▾▏✓⠋⠙") {
			t.Fatalf("%dx%d invalid text or missing plain marker\n%s", w, h, frame)
		}
		rows := strings.Split(frame, "\n")
		for i, line := range rows {
			if ansi.StringWidth(line) != w {
				t.Fatalf("%dx%d row %d has wrong width: %q", w, h, i+1, line)
			}
			rows[i] = strings.Join(strings.Fields(line), " ")
		}
		plain := strings.Join(rows, "\n")
		for _, cue := range cues {
			if !strings.Contains(plain, cue) {
				t.Errorf("%dx%d missing %q\n%s", w, h, cue, frame)
			}
		}
	}
}

func TestPlainKeyboardFocus(t *testing.T) {
	m, dispatch := plainApp(t, &config.Config{}, db.DemoDSN)
	press := func(code rune) { dispatch(step(m, tea.KeyPressMsg{Code: code})) }
	press(tea.KeyDown)
	press(tea.KeyRight)
	checkCues(t, m, panelMain, "[1 Data]", "> customer_id", "> 102")
	press(tea.KeyF7)
	checkCues(t, m, panelMain, "> [x] customer_id", "enter jump", "esc cancel")
	press(tea.KeySpace)
	checkCues(t, m, panelMain, "> [ ] customer_id", "enter apply", "esc cancel")
	press(tea.KeyEscape)
	press(tea.KeyEscape)
	checkCues(t, m, panelSidebar, "> EXPLORER", "> orders")
	press(tea.KeyHome)
	checkCues(t, m, panelSidebar, "> - main")
	press(tea.KeyTab)
	checkCues(t, m, panelMain, "[1 Data]", "> customer_id")
	press(tea.KeyTab)
	checkCues(t, m, panelQuery, "> SQL", "F5 run all")
	step(m, tea.KeyPressMsg{Code: tea.KeyLeft, Mod: tea.ModShift})
	checkCues(t, m, panelQuery, "> SQL", "F6 selection")
	press(tea.KeyRight)
	step(m, controlKey('r'))
	typeText(m, "SELECT 'open")
	press(tea.KeyF6)
	checkCues(t, m, panelQuery, "Warning", "Close the quoted text")
	press(tea.KeyF5)
	checkCues(t, m, panelQuery, "lazydb !", "Error:", "F8 last result")
	press(tea.KeyF8)
	step(m, controlKey('o'))
	checkCues(t, m, panelQuery, "> Results", "> city", "> São Paulo", "esc edit")
}

func TestReducedMotionWithIcons(t *testing.T) {
	m, _ := demoApp(t)
	typeText(m, ":")
	run := startSQL(t, m, "SELECT 1")
	if m.progress != nil || step(m, &progressCue{}) != nil {
		t.Fatal("reduced motion scheduled the query spinner")
	}
	step(m, controlKey('x'))
	if step(m, run()) != nil {
		t.Fatal("cancelled query continued")
	}
	if view := checkFrame(t, m, 32, 12); !strings.Contains(view, "Query cancelled") || strings.Contains(view, "Error:") {
		t.Fatal("cancellation should be distinct from a failure", view)
	}
}

func TestPlainProgressiveResults(t *testing.T) {
	m, dispatch := plainApp(t, &config.Config{}, db.DemoDSN)
	typeText(m, ":")
	value := strings.Repeat("東京 e\u0301 👩‍💻 ", 16)
	sql := "WITH RECURSIVE ns(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM ns WHERE i<1001) SELECT i, '" + value + "' AS route FROM ns"
	run := startSQL(t, m, sql)
	checkCues(t, m, panelQuery, "~ Executing query", "ctrl+x cancel")
	next := step(m, run())
	if m.progress != nil || step(m, &progressCue{}) != nil {
		t.Error("reduced motion scheduled another spinner frame")
	}
	checkCues(t, m, panelQuery, "1 row", "~ partial", "ctrl+x cancel", "東京 e\u0301 👩‍💻")
	step(m, controlKey('o'))
	step(m, tea.KeyPressMsg{Code: tea.KeyRight})
	checkCues(t, m, panelQuery, "> Results", "partial", "> route")
	dispatch(next)
	checkCues(t, m, panelQuery, "> Results", "truncated", "> route", "東京 e\u0301 👩‍💻", "...")
	data, row, col := m.queryeditor.SelectedCell()
	if data == nil || !data.Truncated || row != 0 || col != 1 || data.Rows[row][col] != value || m.queryeditor.SQL() != sql {
		t.Fatal("resize or completion changed the selected cell or SQL")
	}
	step(m, controlKey('k'))
	typeText(m, "Export SQL results as CSV")
	checkCues(t, m, panelQuery, "> Export SQL", "CSV", "enter select", "esc close")
	dispatch(step(m, tea.KeyPressMsg{Code: tea.KeyEnter}))
	checkCues(t, m, panelQuery, "Export CSV", "partial", "1000 rows", "enter review", "esc cancel")
	step(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.dialog != nil || m.queryeditor.Results() != data {
		t.Fatal("cancelling export lost the result")
	}
	// Keep the partial range and field scope visible together at minimum width.
	step(m, tea.KeyPressMsg{Code: tea.KeyF7})
	step(m, tea.KeyPressMsg{Code: tea.KeySpace})
	step(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	step(m, controlKey('k'))
	typeText(m, "Export SQL results as CSV")
	dispatch(step(m, tea.KeyPressMsg{Code: tea.KeyEnter}))
	checkCues(t, m, panelQuery, "partial", "Visible · 1 hidden", "enter review", "esc cancel")
	step(m, tea.KeyPressMsg{Code: tea.KeyF3})
	checkCues(t, m, panelQuery, "partial", "All incl. 1 hidden", "enter review", "esc cancel")
	step(m, tea.KeyPressMsg{Code: tea.KeyF4})
	checkCues(t, m, panelQuery, "Mask fields", "up/down move", "space toggle")
	step(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	typeText(m, "review.csv")
	step(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	checkCues(t, m, panelQuery, "1 hidden", "left", "up/down", "ctrl+y save snapshot")
	step(m, tea.KeyPressMsg{Code: tea.KeyEscape})
}

func TestPlainConfirmations(t *testing.T) {
	m, dispatch := plainApp(t, &config.Config{}, db.DemoDSN)
	m.production = true // Exercise the guard only against the read-only demo.
	press := func(code rune) { dispatch(step(m, tea.KeyPressMsg{Code: code})) }
	typeText(m, ":")
	step(m, controlKey('r'))
	sql := "SELECT '" + strings.Repeat("東京 e\u0301 👩‍💻 ", 24) + "'\nAS route"
	step(m, tea.PasteMsg{Content: sql})
	press(tea.KeyF5)
	checkCues(t, m, panelQuery, "PROD Run SQL", "ctrl+y run", "esc cancel")
	press(tea.KeyEnd)
	press(tea.KeyEnter)
	checkCues(t, m, panelQuery, "PROD Run SQL", "AS route", "ctrl+y run", "esc cancel")
	press(tea.KeyEscape)
	if m.dialog != nil || m.cancelQuery != nil || m.queryeditor.SQL() != sql {
		t.Fatal("escape should preserve the draft without running it")
	}
	press(tea.KeyF5)
	dispatch(step(m, controlKey('y')))
	if data := m.queryeditor.Results(); data == nil || len(data.Rows) != 1 || data.Columns[0] != "route" {
		t.Fatal("explicit approval did not run the reviewed SQL")
	}
	step(m, controlKey('b'))
	press('c')
	press(tea.KeyEscape) // Duplicating the demo prompts for its initial query.
	step(m, controlKey('b'))
	press('x')
	checkCues(t, m, panelMain, "PROD", ">2P", "draft? y", "esc cancel")
	press(tea.KeyEscape)
	if m.confirming || len(m.tabs) != 2 {
		t.Fatal("escape should keep both tabs")
	}
}

func TestPlainSavedProfile(t *testing.T) {
	cfg := &config.Config{ActiveConnIndex: -1, Connections: []config.Connection{
		{Name: "sample"}, {Name: "東京 " + strings.Repeat("e\u0301 👩‍💻 ", 12), Production: true, Keyring: "fixture"},
	}}
	m, _ := plainApp(t, cfg, "")
	step(m, tea.KeyPressMsg{Code: tea.KeyDown})
	checkCues(t, m, panelSidebar, "> PROD", "東京")
	typeText(m, "d")
	checkCues(t, m, panelSidebar, "PROD", "keyring entry", "y delete", "esc cancel")
	step(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if len(cfg.Connections) != 2 || !m.connmanager.Active() {
		t.Fatal("escape should keep both saved profiles")
	}
}
