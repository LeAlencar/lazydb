package tui

import (
	tea "charm.land/bubbletea/v2"

	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/tui/components/grid"
	"github.com/lealencar/lazydb/internal/tui/components/jsonview"
)

func (m *Model) runStatement() tea.Cmd {
	if m.pool == nil {
		m.statusbar.SetStatus("not connected")
		return nil
	}
	return tea.Batch(m.move("j"), m.queryeditor.RunStatement(m.pool.Driver()))
}

func (m *Model) selectSQLScope(expand bool) {
	if !expand {
		m.queryeditor.ShrinkSelection()
		return
	}
	driver := ""
	if m.pool != nil {
		driver = m.pool.Driver()
	}
	m.queryeditor.ExpandSelection(driver)
}

func (m *Model) openJSON() {
	var data *db.QueryResult
	var row, col int
	if m.activePanel == panelQuery && m.queryeditor.Browsing() {
		data, row, col = m.queryeditor.SelectedCell()
	} else if m.tableview.DataActive() {
		g, _ := m.tableview.Record()
		data = g.Data
		row, col = g.Cursor()
	}
	switch {
	case data == nil || row < 0 || row >= len(data.Rows) || col < 0 || col >= len(data.Rows[row]):
		m.notify("JSON inspector", "Select a cell in the table or SQL results first.")
	case data.IsNull(row, col):
		m.notify("JSON inspector", "This cell is SQL NULL.")
	case data.IsBinary(row, col):
		m.notify("JSON inspector", "Select a text cell containing JSON.")
	default:
		tree, err := jsonview.New(data.Rows[row][col])
		if err != nil {
			m.notify("JSON inspector", err.Error())
			return
		}
		m.tree = tree
	}
}

func (m *Model) treeKey(key string) tea.Cmd {
	switch key {
	case "ctrl+c":
		return tea.Quit
	case "esc", "q":
		m.tree = nil
	default:
		if text, copyValue := m.tree.Key(key); copyValue {
			return grid.Copy(text)
		}
	}
	return nil
}
