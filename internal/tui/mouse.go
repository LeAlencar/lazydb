package tui

import (
	tea "charm.land/bubbletea/v2"
)

type divider int

const (
	noDivider divider = iota
	vertical
	horizontal
	sqlVertical
)

func (m *Model) mouse(event tea.MouseMsg) tea.Cmd {
	e := event.Mouse()
	x, y := e.X, e.Y-1 // workspace bar occupies the first row
	_, click := event.(tea.MouseClickMsg)
	_, wheel := event.(tea.MouseWheelMsg)
	if _, ok := event.(tea.MouseReleaseMsg); ok {
		return nil
	}
	if m.confirming {
		return nil
	}
	if m.picker != nil {
		entries := m.matches()
		if wheel {
			if e.Button == tea.MouseWheelDown {
				m.picker.row = max(0, min(m.picker.row+1, len(entries)-1))
			} else {
				m.picker.row = max(0, m.picker.row-1)
			}
		} else if click && e.Button == tea.MouseLeft {
			layout := m.switcherSize(len(entries))
			left, top := (m.width-layout.width)/2, (m.height-layout.height)/2
			row := e.Y - top - 3
			if x < left || x >= left+layout.width || e.Y < top || e.Y >= top+layout.height {
				m.closePicker()
			} else if x < left+layout.listWidth && row >= 0 && row < layout.rows && row+layout.first < len(entries) {
				return m.chooseEntry(entries[row+layout.first])
			}
		}
		return nil
	}
	if _, ok := event.(tea.MouseMotionMsg); ok {
		switch m.drag {
		case vertical:
			m.panes.Explorer = 0
			m.customWidth = min(m.width-34, max(16, x))
		case horizontal:
			m.panes.SQL = 0
			m.customHeight = min(m.height-8, max(9, m.height-2-y))
		case sqlVertical:
			m.resizeSQLSplit(x - m.leftWidth())
			return nil
		default:
			return nil
		}
		m.snapLayout()
		return nil
	}
	if !wheel && (!click || e.Button != tea.MouseLeft) {
		return nil
	}
	m.prefix = false
	if y < 0 {
		return m.tabMouse(e, wheel)
	}
	top, q := m.panelHeights()
	left := m.leftWidth()
	if y >= top+q {
		return nil
	}
	b, localX := m.sqlBuffer, x-left
	if divider := m.sqlDivider(); y >= top && divider > 0 {
		l, r := m.sqlPanes()
		switch {
		case localX == divider:
			if click {
				m.drag = sqlVertical
			}
			return nil
		case localX > divider:
			b, localX = r, localX-divider-1
		default:
			b = l
		}
	}
	if click && x >= left && top > 0 && q > 0 && y == top {
		m.drag = horizontal
		if b != m.sqlBuffer {
			return m.selectBuffer(b)
		}
		if m.split.other != nil {
			return m.move("j")
		}
		return nil
	}
	if click && left > 0 && (x == left-1 || x == left && y > 0) {
		m.drag = vertical
		return nil
	}
	target := panelMain
	if x < left {
		n := m.inspectorHeight()
		if y < top+q-n {
			target = panelSidebar
		} else if click {
			if y >= top+q-m.tableview.RelatedHeight(n) {
				return m.followRecord()
			}
			m.focus(panelMain)
			return m.transition()
		}
	} else if y >= top {
		target = panelQuery
	} else if m.activePanel == panelSidebar && (m.width < 68 || m.zoomed) {
		target = panelSidebar
	}
	if target == panelMain && y > 0 && m.tableview.Loading() {
		return nil
	}
	if wheel {
		delta, code := 1, tea.KeyDown
		if e.Button == tea.MouseWheelUp {
			delta, code = -1, tea.KeyUp
		}
		var cmd tea.Cmd
		switch target {
		case panelSidebar:
			m.sidebar, cmd = m.sidebar.Update(tea.KeyPressMsg{Code: code})
		case panelMain:
			if g := m.tableview.ActiveGrid(); g != nil && g.Detail() {
				g.Wheel(e.Button, x-left, y-1, m.width-left-1, top-2)
				return nil
			}
			m.tableview, cmd = m.tableview.Update(tea.KeyPressMsg{Code: code})
		case panelQuery:
			if b.queryeditor.RecordWheel(e.Button, localX, y-top) {
				return nil
			}
			b.queryeditor.Scroll(delta)
		}
		return cmd
	}
	if target != panelSidebar {
		m.sidebar.StopFilter()
	}
	var cmd tea.Cmd
	switch target {
	case panelSidebar:
		cmd = m.sidebar.Click(y)
	case panelMain:
		if y == 1 && m.tableview.SelectHeader(x-left) {
			if e.Mod&tea.ModShift != 0 {
				return m.startFilter()
			}
			return m.sortColumn()
		}
		m.tableview.Click(x-left, y)
	case panelQuery:
		// Hit-test the visible window before changing focus or editor mode.
		selected := b.review == "" && b.queryeditor.Click(localX, y-top)
		if b != m.sqlBuffer {
			return m.selectBuffer(b)
		}
		if selected && m.split.other == nil && top > 0 && m.filterDemoCity() {
			target = panelMain
		}
	}
	m.focus(target)
	return tea.Batch(cmd, m.transition())
}
