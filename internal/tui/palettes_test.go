package tui

import (
	"image/color"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/theme"
)

func TestAppearancePresetPicker(t *testing.T) {
	defer theme.Configure(config.Appearance{})
	off := false
	cfg := config.Config{Appearance: config.Appearance{
		Theme: "terminal", Icons: &off, ReducedMotion: true, SidebarWidth: 26,
		Colors: map[string]string{"accent": "42"},
	}}
	m := NewWithDSN(&cfg, "unused")
	defer m.Close()
	step(&m, tea.WindowSizeMsg{Width: 80, Height: 24})
	typeText(&m, ":SELECT 1")
	m.production = true
	for _, p := range theme.Presets {
		t.Run(p.Label, func(t *testing.T) {
			step(&m, controlKey('k'))
			typeText(&m, "appearance "+string(p.Name))
			if !strings.Contains(checkFrame(t, &m, 80, 24), "> Appearance  "+p.Label) {
				t.Fatalf("missing preset or plain selector for %s", p.Label)
			}
			step(&m, tea.KeyPressMsg{Code: tea.KeyEnter})
			step(&m, tea.BackgroundColorMsg{Color: color.White})
			if m.picker != nil || !m.manualTheme || theme.Active.Name != p.Name || theme.Active.Primary != lipgloss.Color("42") || theme.Icons {
				t.Fatal("preset or current appearance overrides lost")
			}
			if m.activePanel != panelQuery || m.queryeditor.SQL() != "SELECT 1" || m.leftWidth() != 26 || cfg.Appearance.Theme != "terminal" {
				t.Fatal("preview changed editor, layout or saved settings")
			}
			banner := lipgloss.NewStyle().Foreground(p.Error).Bold(true).Render(" PROD  ")
			bar, _ := m.workspaceBar()
			if !strings.Contains(bar, banner) {
				t.Fatalf("missing production color in %q", bar)
			}
			m.confirmSQL(m.queryeditor.SQL())
			if !strings.Contains(checkFrame(t, &m, 32, 12), "PROD") {
				t.Fatal("compact confirmation lost production warning")
			}
			step(&m, tea.KeyPressMsg{Code: tea.KeyEscape})
		})
	}
	step(&m, controlKey('k'))
	typeText(&m, "restore base appearance")
	step(&m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if theme.Active.Name != theme.Terminal || theme.Active.Bg != nil || theme.Active.Fg != nil {
		t.Fatal("restore did not return to the terminal palette")
	}
}
