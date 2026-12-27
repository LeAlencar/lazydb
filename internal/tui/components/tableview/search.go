package tableview

import "slices"

// FocusColumn resolves the original name against the new page. The order of
// columns in a query result can differ from the catalog's ordinal positions.
func (m *Model) FocusColumn(name string) bool {
	g, _ := m.Record()
	if g.Data == nil {
		return false
	}
	column := slices.Index(g.Data.Columns, name)
	if column < 0 {
		return false
	}
	row, _ := g.Cursor()
	m.grids[TabData].SetCursor(row, column)
	m.SelectTab(TabData)
	return true
}

func (m *Model) FocusIndex(name string) bool {
	g := &m.grids[TabIndexes]
	if m.metadataLoading || m.indexError != "" || g.Data == nil {
		return false
	}
	for i, row := range g.Data.Rows {
		if row[0] == name {
			g.SetCursor(i, 0)
			m.SelectTab(TabIndexes)
			return true
		}
	}
	return false
}
