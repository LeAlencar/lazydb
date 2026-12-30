package tui

import tea "charm.land/bubbletea/v2"

// Keep search and export work on its own tab. Only tab navigation passes
// through these overlays. Editing and production prompts remain modal.
func (m Model) canSwitchDuringActivity() bool {
	if d := m.dialog; d != nil {
		if d.mode == reportDialog {
			return d.cancel != nil || m.prefix
		}
		return d.mode == savingDialog && d.export != nil || d.mode == messageDialog && m.prefix
	}
	p := m.picker
	return p != nil && (p.catalog || p.history || p.cancel != nil)
}

func (m *Model) activityNavigation(msg tea.Msg) (tea.Cmd, bool) {
	switch v := msg.(type) {
	case tea.KeyPressMsg:
		key := v.String()
		if key == "ctrl+b" {
			m.prefix = true
			return nil, true
		}
		if m.prefix && key != "ctrl+c" {
			m.prefix = false
			return m.tabKey(key), true
		}
	case tea.MouseClickMsg:
		if m.mouseEnabled && v.Y == 0 && v.Button == tea.MouseLeft {
			return m.tabMouse(v.Mouse(), false), true
		}
	case tea.MouseWheelMsg:
		if m.mouseEnabled && v.Y == 0 {
			return m.tabMouse(v.Mouse(), true), true
		}
	}
	return nil, false
}

func (m *Model) tabKey(key string) tea.Cmd {
	switch key {
	case "c":
		return m.openConnection(m.dsn, m.ssh)
	case "n":
		m.activate((m.current + 1) % len(m.tabs))
	case "p":
		m.activate((m.current + len(m.tabs) - 1) % len(m.tabs))
	default:
		if len(key) == 1 && key[0] >= '1' && key[0] <= '9' {
			m.activate(int(key[0] - '1'))
		}
	}
	return nil
}

func (m *Model) tabMouse(e tea.Mouse, wheel bool) tea.Cmd {
	m.prefix = false
	if wheel {
		delta := 1
		if e.Button == tea.MouseWheelUp {
			delta = -1
		}
		m.activate((m.current + len(m.tabs) + delta) % len(m.tabs))
		return nil
	}
	_, hits := m.workspaceBar()
	for _, hit := range hits {
		if e.X >= hit.start && e.X < hit.end {
			if hit.index < 0 {
				return m.openConnection(m.dsn, m.ssh)
			}
			if hit.index == m.current && m.dialog == nil && m.picker == nil {
				m.showLocation()
				return nil
			}
			m.activate(hit.index)
			return nil
		}
	}
	if m.picker == nil && m.dialog == nil {
		m.picker = &switcher{row: m.current}
	}
	return nil
}
