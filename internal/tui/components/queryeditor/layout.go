package queryeditor

// SetResultLayout sets the preference for this tab before SetPaneSize.
// A narrow buffer can stack its own results even when its peer has room.
func (m *Model) SetResultLayout(beside bool, editorPercent int) {
	m.beside, m.editorPercent = beside, editorPercent
}

func (m Model) sideBySide() bool { return !m.focusMode && m.beside && m.width >= 65 && m.height >= 3 }

func (m Model) editorWidth() int {
	if !m.sideBySide() {
		return m.width
	}
	percent := m.editorPercent
	if percent == 0 {
		percent = 50
	}
	return min(m.width-33, max(32, (m.width-1)*percent/100))
}

// Coordinates cover the grid or completion body, excluding the heading
// and right padding. Drawing, pointer input and paging use the same bounds.
type resultArea struct{ x, y, width, height int }

func (m Model) resultArea() resultArea {
	x, y := 0, m.editorHeight()+2
	if m.sideBySide() {
		x, y = m.editorWidth()+1, 1
	}
	return resultArea{x, y, m.width - x - 1, m.height - y}
}

func (m Model) ResultWidth() int { return m.resultArea().width }
