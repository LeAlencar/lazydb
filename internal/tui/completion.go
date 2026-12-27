package tui

import (
	"context"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/lealencar/lazydb/internal/completion"
	"github.com/lealencar/lazydb/internal/tui/components/queryeditor"
)

func (m *Model) completionInput(msg tea.Msg) (tea.Cmd, bool) {
	k, ok := msg.(tea.KeyPressMsg)
	if !ok || m.activePanel != panelQuery || m.queryeditor.Browsing() {
		return nil, false
	}
	switch k.String() {
	case "f2", "ctrl+space", "ctrl+@":
		return m.completeSQL(), true
	case "esc", "tab", "shift+tab":
		if m.queryeditor.Completing() {
			var cmd tea.Cmd
			m.queryeditor, cmd = m.queryeditor.Update(msg)
			return cmd, true
		}
	}
	return nil, false
}

func (m *Model) completeSQL() tea.Cmd {
	if m.pool == nil {
		m.statusbar.SetStatus("not connected")
		return nil
	}
	catalog := m.metadata()
	owner, sql, caret := m.queryeditor.BeginCompletion(m.catalogCtx)
	return request(owner, 5*time.Second, func(ctx context.Context) tea.Msg {
		// Explorer may still be displaying names from before a refresh.
		tables, err := catalog.ListTables(ctx, "")
		matches := completion.Suggest(ctx, catalog, tables, sql, caret)
		matches.Partial = matches.Partial || err != nil
		return queryeditor.CompletionMsg{Owner: owner, Matches: matches}
	})
}
