package tui

import (
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
)

func TestSQLSelectionSplitBuffers(t *testing.T) {
	m, drive := plainApp(t, &config.Config{}, db.DemoDSN)
	key := bookmarkKeys(m, drive)
	prefix := controlKey('b')
	up := tea.KeyPressMsg{Code: tea.KeyUp, Mod: tea.ModAlt}
	down := tea.KeyPressMsg{Code: tea.KeyDown, Mod: tea.ModAlt}
	checkFrame(t, m, 144, 40)
	key(":", controlKey('r'), "SELECT '左'", up, prefix, "v", "SELECT '右'", down, up, up)
	left, right := m.sqlPanes()
	if m.sqlBuffer != right || left == nil || m.hasRunningSQL() {
		t.Fatal("selection changed pane or submitted a query")
	}
	key(prefix, tea.KeyTab, down, " + 1")
	checkFrame(t, m, 32, 12)
	key(prefix, tea.KeyTab, down, "2")
	if m.activePanel != panelQuery || m.sqlBuffer != right || m.hasRunningSQL() ||
		left.queryeditor.SQL() != "SELECT '左' + 1" || right.queryeditor.SQL() != "SELECT 2" {
		t.Fatalf("lost per-buffer caret or selection: %q, %q", left.queryeditor.SQL(), right.queryeditor.SQL())
	}
}
