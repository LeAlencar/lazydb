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
	if slices.ContainsFunc(entries, clickHouseUnsupportedAction) || strings.Contains(help, "edit cell") {
		t.Fatal("advertised unsupported actions")
	}
	// F4 masks fields in export dialogs, but cannot run a query plan here.
	for _, binding := range m.sqlKeys() {
		if binding.Help().Key == "F4" || binding.Help().Desc == "plan" {
			t.Fatal("advertised query plans in the ClickHouse SQL editor")
		}
	}
	if !strings.Contains(help, "mask fields") {
		t.Fatal("export help lost the mask shortcut")
	}
	if m.startEdit() != nil || m.dialog == nil || m.dialog.mode != messageDialog || m.activePanel != panelMain {
		t.Fatal("editor opened or stole focus")
	}
}
