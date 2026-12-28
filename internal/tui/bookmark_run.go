package tui

import (
	"context"
	"errors"
	"fmt"

	tea "charm.land/bubbletea/v2"

	"github.com/lealencar/lazydb/internal/bookmark"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/tui/components"
	"github.com/lealencar/lazydb/internal/tui/components/queryeditor"
)

// An opened template is editable SQL. Recognize its typed markers on normal
// editor submissions too, including F6. Quoted examples and comments alone
// do not switch the editor into parameter mode.
func (m *Model) promptTemplate(query string) (tea.Cmd, bool) {
	if !queryeditor.HasTemplateMarker(query, m.pool.Driver()) {
		return nil, false
	}
	m.queryeditor.CancelRun()
	if m.dialog != nil {
		m.statusbar.SetStatus("busy · query cancelled")
		return nil, true
	}
	// Never send a malformed template down the writable editor path.
	t, err := bookmark.Template(query)
	if err != nil {
		m.notify("Invalid template", err.Error())
		return nil, true
	}
	m.dialog = &dialog{mode: bookmarkMode, bookmark: &bookmarkDialog{template: t}}
	return m.promptBookmarkValue(), true
}

func (m *Model) promptBookmarkValue() tea.Cmd {
	b := m.dialog.bookmark
	if m.pool == nil || m.cancelQuery != nil {
		m.notify("Read-only SQL", "Wait for an idle connection.")
		return nil
	}
	if i := len(b.values); i < len(b.template.Parameters) {
		p := b.template.Parameters[i]
		example := map[string]string{"int": "signed integer", "bool": "true or false", "date": "YYYY-MM-DD", "month": "YYYY-MM", "text": "text (may be empty)"}
		label := fmt.Sprintf("Parameter %d/%d", i+1, len(b.template.Parameters))
		return m.bookmarkField(bookmarkValue, label, example[p.Type], p.Name+" · "+p.Type)
	}
	args, err := b.template.Args(b.values)
	if err != nil {
		m.notify("Read-only SQL", err.Error())
		return nil
	}
	b.args, b.stage = args, bookmarkRun
	// Reuse the production target and full scrollable statement. Only the
	// read-only handler below can consume this confirmation.
	m.confirmSQL(b.template.SQL(m.pool.Driver()))
	d := m.dialog
	d.mode, d.bookmark = bookmarkMode, b
	if !m.production {
		d.title = "Run read-only SQL?"
	}
	if len(args) > 0 {
		d.lines = append(d.lines, "", components.Title("Parameters in bind order"))
		for i, arg := range args {
			d.lines = append(d.lines, fmt.Sprintf("%3d   %#v", i+1, arg))
		}
	}
	return nil
}

func (m *Model) runBookmark() tea.Cmd {
	d := m.dialog
	m.dialog = nil
	if m.pool == nil || m.cancelQuery != nil || !m.queryeditor.BeginRead() {
		m.notify("Read-only SQL", "Wait for an idle connection.")
		return nil
	}
	pool, args := m.pool, d.bookmark.args
	run := func(ctx context.Context, sql string, emit func(*db.QueryResult) error) (*db.QueryResult, error) {
		result, err := db.ReadBatches(ctx, pool, sql, args, emit)
		if err != nil && ctx.Err() == nil {
			// Driver diagnostics may contain submitted values.
			return nil, errors.New("Read-only query failed. Check the statement, types and permissions.")
		}
		return result, err
	}
	cmd := executeUserQueryCmd(m.beginSQL(m.sqlBuffer), m.sqlBuffer, d.sql, run)
	return tea.Batch(cmd, m.queryeditor.Init(), m.move("j"))
}
