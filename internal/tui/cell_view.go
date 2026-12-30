package tui

// A report owns an already masked snapshot. Never fall through to the
// underlying table or SQL results while it or another dialog is open.
func (m *Model) syncCell() bool {
	if m.dialog != nil {
		r := m.dialog.report
		return r != nil && r.stage == reportSample && r.matches(m) && m.cell.Current(r.sample.Data)
	}
	g := m.activeGrid()
	if g == nil || !m.cell.Current(g.Data) {
		return false
	}
	m.cell.Partial = g.Partial
	return true
}

func (m *Model) inspectCell() {
	if g := m.activeGrid(); g != nil {
		m.cell = g.InspectCell()
	}
}
