package grid

import "github.com/lealencar/lazydb/internal/tui/components/cellview"

// InspectCell uses the selected source ordinal, even in a reordered grid
// or a record with duplicate names. The host retains all navigation state.
func (m *Model) InspectCell() *cellview.Model {
	return cellview.New(m.Data, m.row, m.col, m.RowOffset)
}
