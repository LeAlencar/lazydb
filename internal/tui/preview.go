package tui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/tui/components"
)

func (m Model) sqlPreviewLines(sql string) []string {
	display := strings.Split(sql, "\n")
	for i, line := range display {
		display[i] = render.Cell(line)
	}
	lines, _ := render.SQL(strings.Join(display, "\n"), min(m.width-2, 88)-4, true, -1, 0)
	return lines
}

func (m *Model) previewSQL() tea.Cmd {
	if !m.tableview.DataActive() || m.pool == nil {
		m.notify("Table SQL", "Open a table first.")
		return nil
	}
	sql, args, err := m.tableview.PreviewSQL(m.pool)
	if err != nil {
		m.notify("Table SQL", err.Error())
		return nil
	}
	lines := m.sqlPreviewLines(sql)
	if len(args) != 0 {
		lines = append(lines, "", components.Title("Parameters in bind order"))
		for i, v := range args {
			lines = append(lines, fmt.Sprintf("%3d   %q", i+1, v))
		}
	}
	lines = append(lines, "", components.Muted("All matching rows · paging omitted"))
	if m.tableview.Bookmark().City != "" {
		lines = append(lines, components.Muted("The local demo city filter is omitted."))
	}
	m.dialog = &dialog{title: "Table SQL", lines: lines, copyText: sql}
	return nil
}
