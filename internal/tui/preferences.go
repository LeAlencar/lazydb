package tui

import (
	"os"
	"slices"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/theme"
)

func (m *Model) configureKeys() {
	m.keyAction = make(map[string]string)
	m.keyLabel = make(map[string]string)
	defaults := (&config.Config{}).BrowserKeys()
	for _, original := range defaults {
		m.keyAction[original] = ""
	}
	for action, replacement := range m.cfg.BrowserKeys() {
		original := defaults[action]
		m.keyLabel[original], m.keyAction[replacement] = replacement, original
	}
}

func (m Model) labels(keys []key.Binding) []key.Binding {
	keys = slices.Clone(keys)
	for i, binding := range keys {
		h := binding.Help()
		if k, ok := m.keyLabel[h.Key]; ok {
			keys[i].SetHelp(k, h.Desc)
		}
	}
	return keys
}

func (m *Model) useAppearance(a config.Appearance) tea.Cmd {
	m.sessionPalette = ""
	m.manualTheme = theme.Configure(a)
	if !m.manualTheme && m.lightBackground {
		theme.Set(theme.Light)
	}
	m.sidebarWidth = a.SidebarWidth
	m.relatedPreview = a.RelatedPreview == nil || *a.RelatedPreview
	m.reducedMotion = a.ReducedMotion || os.Getenv("LAZYDB_REDUCE_MOTION") == "1"
	m.mouseEnabled = (a.Mouse == nil || *a.Mouse) && os.Getenv("LAZYDB_MOUSE") != "0"
	m.restyle()
	m.snapLayout()
	if !m.manualTheme {
		return tea.RequestBackgroundColor
	}
	return nil
}
