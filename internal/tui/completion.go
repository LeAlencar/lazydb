package tui

import (
	"context"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/lealencar/lazydb/internal/completion"
	"github.com/lealencar/lazydb/internal/db"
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
	pool, schemas := m.pool, m.sidebar.Schemas()
	owner, sql, caret := m.queryeditor.BeginCompletion(m.session)
	return request(owner, 5*time.Second, func(ctx context.Context) tea.Msg {
		var tables []db.TableInfo
		for _, schema := range schemas {
			tables = append(tables, schema.Tables...)
		}
		return queryeditor.CompletionMsg{Owner: owner, Matches: completion.Suggest(ctx, pool, tables, sql, caret)}
	})
}
