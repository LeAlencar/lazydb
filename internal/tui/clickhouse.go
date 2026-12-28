package tui

import "charm.land/bubbles/v2/key"

func (m Model) clickHouse() bool {
	return m.workspace != nil && m.pool != nil && m.pool.Driver() == "clickhouse"
}

func clickHouseUnsupportedAction(entry paletteEntry) bool {
	switch entry.action {
	case "edit", "plan", "children", "follow", "relationships", "diagram":
		return true
	}
	return false
}

func clickHouseUnsupportedKey(binding key.Binding) bool {
	switch binding.Help().Key {
	case "e", "o", "O":
		return true
	}
	return binding.Help().Desc == "follow link"
}
