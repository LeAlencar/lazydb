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
)

func firstUseApp(t *testing.T, dsn string) (*Model, func(tea.Cmd)) {
	t.Helper()
	dir := t.TempDir()
	t.Chdir(dir)
	for _, key := range []string{"HOME", "APPDATA", "USERPROFILE", "XDG_CONFIG_HOME"} {
		t.Setenv(key, dir)
	}
	m, dispatch := configuredApp(t, &config.Config{}, dsn)
	checkFrame(t, m, 144, 44)
	return m, dispatch
}

// Rehearse the facilitator key. This checks the fixtures, never human timing.
func TestFirstUseNavigation(t *testing.T) {
	m, dispatch := firstUseApp(t, "")
	if screen := checkFrame(t, m, 144, 44); !strings.Contains(screen, "Explore sample data") || m.pool != nil {
		t.Fatal("expected the empty landing screen")
	}
	open := step(m, tea.KeyPressMsg{Code: 's', Text: "s"})
	if open == nil {
		t.Fatal("no demo action")
	}
	dispatch(step(m, open()))
	press := func(key rune) { dispatch(step(m, tea.KeyPressMsg{Code: key})) }
	checkRow := func(table string, count int, want ...string) {
		t.Helper()
		g, _ := m.tableview.Record()
		row, _ := g.Cursor()
		if m.activePanel != panelMain || m.tableview.TableName() != table ||
			g.Data == nil || len(g.Data.Rows) != count || !slices.Equal(g.Data.Rows[row], want) {
			t.Fatalf("expected %s row %v\n%s", table, want, checkFrame(t, m, 144, 44))
		}
	}
	checkRow("orders", 7, "101", "1", "92.75", "paid")
	press(tea.KeyDown)
	checkRow("orders", 7, "102", "2", "154.25", "paid")
	press('o')
	checkRow("customers", 1, "2", "João", "Belém")
	press(tea.KeyBackspace)
	checkRow("orders", 7, "102", "2", "154.25", "paid")
	if cmd := step(m, controlKey('c')); cmd == nil || cmd() != (tea.QuitMsg{}) {
		t.Fatal("Ctrl+C should quit the unmodified navigation demo")
	}
}

func TestFirstUseExports(t *testing.T) {
	key, err := filepath.Abs("../../docs/first-use/facilitator")
	if err != nil {
		t.Fatal(err)
	}
	m, dispatch := firstUseApp(t, db.DemoDSN)
	press := func(code rune) { dispatch(step(m, tea.KeyPressMsg{Code: code})) }
	// Prepare the same page for every scope prediction.
	press(tea.KeyRight)
	press(tea.KeyRight)
	press(tea.KeyRight)
	press('=') // status = paid
	press(tea.KeyDown)
	press(tea.KeyF7)
	typeText(m, "customer_id")
	press(tea.KeySpace)
	press(tea.KeyEnter)
	g, _ := m.tableview.Record()
	row, _ := g.Cursor()
	if g.Data == nil || len(g.Data.Rows) != 4 || g.Data.Rows[row][0] != "102" ||
		g.ColumnCount() != 3 || g.ColumnPosition(1) != -1 ||
		m.queryeditor.Results() == nil || len(m.queryeditor.Results().Rows) != 5 {
		t.Fatal("scope fixture must have four paid orders, customer_id hidden and five city results")
	}

	save := func(action, file string, cues ...string) {
		t.Helper()
		step(m, controlKey('k'))
		typeText(m, action)
		press(tea.KeyEnter)
		if m.dialog == nil || m.dialog.mode != exportDialog {
			t.Fatalf("expected export prompt\n%s", checkFrame(t, m, 144, 44))
		}
		typeText(m, file)
		press(tea.KeyEnter)
		review := checkFrame(t, m, 144, 44)
		for _, cue := range append(cues, "Review CSV", file, "ctrl+y save snapshot") {
			if !strings.Contains(review, cue) {
				t.Fatalf("expected %q in review\n%s", cue, review)
			}
		}
		dispatch(step(m, controlKey('y')))
		want, err := os.ReadFile(filepath.Join(key, file))
		if err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(file)
		if err != nil || string(got) != strings.ReplaceAll(string(want), "\r\n", "\n") {
			t.Fatalf("check %s against the study key: %v\n%s", file, err, got)
		}
	}
	// Only the automated rehearsal writes the hypothetical table page.
	save("Export table page as CSV", "page.csv", "main.orders", "page 1", "4 rows", "Visible · 1 hidden")
	press(tea.KeyEscape)
	press(':')
	step(m, controlKey('r'))
	step(m, tea.PasteMsg{Content: "SELECT id, total FROM orders WHERE status = 'shipped' ORDER BY id;"})
	press(tea.KeyF5)
	save("Export SQL results as CSV", "shipped.csv", "SQL results", "2 rows", "Loaded snapshot only")

	// Saving CSV leaves the SQL draft unsaved. Quit from the export receipt.
	if step(m, controlKey('c')) != nil {
		t.Fatal("expected a confirmation before quitting with the export query")
	}
	prompt := checkFrame(t, m, 144, 44)
	if !strings.Contains(prompt, "Quit with unsaved SQL?") || !strings.Contains(prompt, "ctrl+y quit") {
		t.Fatalf("missing quit instructions\n%s", prompt)
	}
	if cmd := step(m, controlKey('y')); cmd == nil || cmd() != (tea.QuitMsg{}) {
		t.Fatal("Ctrl+Y should confirm quitting the export demo")
	}
}
