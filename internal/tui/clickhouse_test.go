package tui

import (
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

type clickHouseTab struct{ unicodeTab }

func (clickHouseTab) Driver() string { return "clickhouse" }

func TestClickHouseReadOnlyBrowser(t *testing.T) {
	m := testApp(t)
	m.pool = clickHouseTab{}
	m.focus(panelMain)
	for _, width := range []int{32, 80, 160} {
		step(&m, tea.WindowSizeMsg{Width: width, Height: 24})
		bar, _ := m.workspaceBar()
		if ansi.StringWidth(bar) != width || width == 160 && !strings.Contains(ansi.Strip(bar), "READ ONLY") {
			t.Errorf("read-only indicator at %d: %q", width, ansi.Strip(bar))
		}
	}
	entries, _ := m.paletteSource()
	help := ansi.Strip(strings.Join(m.helpLines(), "\n"))
	if slices.ContainsFunc(entries, clickHouseUnsupportedAction) || strings.Contains(help, "edit cell") || strings.Contains(help, "F4") {
		t.Fatal("advertised unsupported actions")
	}
	if m.startEdit() != nil || m.dialog == nil || m.dialog.mode != messageDialog || m.activePanel != panelMain {
		t.Fatal("editor opened or stole focus")
	}
}
