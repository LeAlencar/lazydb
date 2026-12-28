package tui

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
)

var updateLayout = flag.Bool("update-layout", false, "rewrite terminal snapshots in testdata/layout")

func TestTerminalLayout(t *testing.T) {
	for _, size := range []tea.WindowSizeMsg{
		{Width: 32, Height: 12},
		{Width: 80, Height: 24},
		{Width: 144, Height: 44},
	} {
		dimensions := fmt.Sprintf("%dx%d", size.Width, size.Height)
		t.Run(dimensions, func(t *testing.T) {
			// configuredApp drives the demo synchronously with reduced motion.
			// Disable the debounced lookup so no frame depends on a timer.
			cfg := &config.Config{Appearance: config.Appearance{Theme: "dark", RelatedPreview: new(false)}}
			m, dispatch := configuredApp(t, cfg, db.DemoDSN)
			step(m, size)
			press := func(code rune) { dispatch(step(m, tea.KeyPressMsg{Code: code})) }
			snapshot := func(name string, focus panel) {
				t.Run(name, func(t *testing.T) {
					if m.activePanel != focus {
						t.Fatalf("focused panel %d, want %d", m.activePanel, focus)
					}
					if m.animating || m.cancelQuery != nil || m.queryeditor.Results() == nil {
						t.Fatalf("demo did not settle\n%s", ansi.Strip(m.View().Content))
					}
					path := filepath.Join("testdata", "layout", dimensions+"-"+name+".golden")
					checkLayoutSnapshot(t, path, size, m.View().Content)
				})
			}

			press(tea.KeyDown) // order 102
			press(tea.KeyRight)
			order := m.tableview.Bookmark()
			snapshot("orders", panelMain)
			press('o') // follow customer_id
			snapshot("parent", panelMain)
			press('V')
			snapshot("dialog", panelMain)
			press(tea.KeyEscape)
			step(m, controlKey('b'))
			press(tea.KeyBackspace)
			snapshot("history", panelMain)
			press(tea.KeyEnter)
			if got := m.tableview.Bookmark(); m.tableview.TableName() != "orders" || got.Row != order.Row || got.Column != order.Column {
				t.Fatal("jump back did not restore the selected order and column")
			}
			press(tea.KeyEscape)
			press(tea.KeyUp)
			snapshot("explorer", panelSidebar)

			press(':')
			// Exercise wide cells, a combining accent and a joined emoji in
			// both wrapped SQL and truncated result cells.
			const route = "東京 · Cafe\u0301 👩‍💻 · 京都 → 大阪 → 上海 → 深圳 → 香港 → 新加坡 → München → Zürich → Bogotá → São Paulo → "
			m.queryeditor.SetQuery("SELECT name, '" + route + "' || city AS route\nFROM customers\nORDER BY customer_id;")
			press(tea.KeyF5)
			m.statusbar.SetExecDuration(0)
			snapshot("sql", panelQuery)
			step(m, controlKey('o'))
			press(tea.KeyDown)
			snapshot("results", panelQuery)
		})
	}
}

func layoutRows(t *testing.T, size tea.WindowSizeMsg, frame string) []string {
	t.Helper()
	if !utf8.ValidString(frame) {
		t.Fatal("frame contains invalid UTF-8")
	}
	lines := strings.Split(ansi.Strip(frame), "\n")
	if len(lines) != size.Height {
		t.Fatalf("got %d rows, want %d", len(lines), size.Height)
	}
	for i, line := range lines {
		if width := ansi.StringWidth(line); width != size.Width {
			t.Fatalf("row %d has %d cells, want %d: %q", i+1, width, size.Width, line)
		}
		lines[i] = strings.TrimRight(line, " ")
	}
	return lines
}

func checkLayoutSnapshot(t *testing.T, path string, size tea.WindowSizeMsg, frame string) {
	t.Helper()
	lines := layoutRows(t, size, frame)
	if *updateLayout {
		got := strings.Join(lines, "\n") + "\n"
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0644); err != nil {
			t.Fatal(err)
		}
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Split(strings.TrimSuffix(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n"), "\n")
	if len(want) != len(lines) {
		t.Fatalf("%s has %d rows, want %d", path, len(want), len(lines))
	}
	for i, line := range lines {
		if line != want[i] {
			t.Fatalf("%s row %d changed (see docs/layout-tests.md)\nwant %q\n got %q", path, i+1, want[i], line)
		}
	}
}
