package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/render"
)

func (m *Model) previewFormat() tea.Cmd {
	if m.pool == nil {
		m.notify("Format SQL", "Connect to a database to choose the SQL dialect.")
		return nil
	}
	cmd := m.move("j")
	driver := m.pool.Driver()
	edit, err := m.queryeditor.PreviewFormat(driver)
	if err != nil {
		m.notify("Format SQL", err.Error())
		return cmd
	}
	lines := strings.Split(edit.SQL(), "\n")
	for i := range lines {
		lines[i] = render.Cell(lines[i])
	}
	engine := config.Connection{Driver: driver}.Engine().Name
	m.dialog = &dialog{mode: formatDialog, title: "Format SQL · " + engine, lines: lines, edit: edit}
	return cmd
}

func (m *Model) applyFormat() {
	edit := m.dialog.edit
	m.dialog = nil
	if err := m.queryeditor.ApplyFormat(edit); err != nil {
		m.notify("Format SQL", err.Error())
	}
}
