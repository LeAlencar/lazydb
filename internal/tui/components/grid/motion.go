package grid

import "strings"

// Move handles only cursor motions. A count never replays a key event or
// invokes commands such as copy, edit or page loading.
func (m *Model) Move(key string, count, width int) bool {
	if m.Detail() || m.ColumnCount() == 0 {
		return false
	}
	row, col := m.Cursor()
	step := max(1, count)
	switch key {
	case "j", "down":
		row += step
	case "k", "up":
		row -= step
	case "h", "left":
		col = m.StepColumn(width, col, -step)
	case "l", "right":
		col = m.StepColumn(width, col, step)
	case "g", "G":
		row = step - 1
		if key == "G" && count == 0 {
			row = len(m.Data.Rows) - 1
		}
	case "0":
		col = m.StepColumn(width, col, -m.ColumnCount())
	case "$":
		col = m.StepColumn(width, col, m.ColumnCount())
	default:
		return false
	}
	m.SetCursor(row, col)
	return true
}

// Find starts after the selected cell, wraps once and considers the current
// cell last. Walk the same projected, pinned order as the arrow keys. Keep
// at most count hits so even a large repeat scans the loaded cells only once.
func (m *Model) Find(term string, backward bool, count, width int) bool {
	cols := m.ColumnCount()
	if m.Detail() || cols == 0 || len(m.Data.Rows) == 0 || term == "" {
		return false
	}
	needle := strings.ToLower(term)
	rows := len(m.Data.Rows)
	row, col := m.Cursor()
	delta := 1
	if backward {
		delta = -1
	}
	var hits [][2]int
	for range rows * cols {
		next := m.StepColumn(width, col, delta)
		if next == col {
			row = (row + delta + rows) % rows
			next = m.StepColumn(width, col, -delta*cols)
		}
		col = next
		if strings.Contains(strings.ToLower(m.Field(row, col)), needle) {
			hits = append(hits, [2]int{row, col})
			if len(hits) >= count {
				break
			}
		}
	}
	if len(hits) == 0 {
		return false
	}
	hit := hits[(max(1, count)-1)%len(hits)]
	m.SetCursor(hit[0], hit[1])
	return true
}
