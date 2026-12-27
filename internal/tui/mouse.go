package tui

import (
	tea "charm.land/bubbletea/v2"
)

type divider int

const (
	noDivider divider = iota
	vertical
	horizontal
)

func (m *Model) mouse(event tea.MouseMsg) tea.Cmd {
	e := event.Mouse()
	x, y := e.X, e.Y-1 // workspace bar occupies the first row
	_, click := event.(tea.MouseClickMsg)
	_, wheel := event.(tea.MouseWheelMsg)
	if _, ok := event.(tea.MouseReleaseMsg); ok {
		m.drag = noDivider
		return nil
	}
	if m.confirming {
		return nil
	}
	if m.picker != nil {
		w, h, start, entries := m.switcherSize()
		if wheel {
			if e.Button == tea.MouseWheelDown {
				m.picker.row = max(0, min(m.picker.row+1, len(entries)-1))
			} else {
				m.picker.row = max(0, m.picker.row-1)
			}
		} else if click && e.Button == tea.MouseLeft {
			left, top := (m.width-w)/2, (m.height-h)/2
			row := e.Y - top - 3 + start
			if x < left || x >= left+w || e.Y < top || e.Y >= top+h {
				m.closePicker()
			} else if e.Y >= top+3 && e.Y < top+h-2 && row < len(entries) {
				return m.chooseEntry(entries[row])
			}
		}
		return nil
	}
	if _, ok := event.(tea.MouseMotionMsg); ok {
		switch m.drag {
		case vertical:
			m.customWidth = min(m.width-34, max(16, x))
		case horizontal:
			m.customHeight = min(m.height-8, max(9, m.height-2-y))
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
		if wheel {
			delta := 1
			if e.Button == tea.MouseWheelUp {
				delta = -1
			}
			m.activate((m.current + len(m.tabs) + delta) % len(m.tabs))
			return nil
		}
		_, hits := m.workspaceBar()
		for _, hit := range hits {
			if x >= hit.start && x < hit.end {
				if hit.index < 0 {
					return m.openConnection(m.dsn, m.ssh)
				}
				m.activate(hit.index)
				return nil
			}
		}
		m.picker = &switcher{row: m.current}
		return nil
	}
	top, q := m.panelHeights()
	left := m.leftWidth()
	if y >= top+q {
		return nil
	}
	if click && x >= left && top > 0 && q > 0 && y == top {
		m.drag = horizontal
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
			m.tableview, cmd = m.tableview.Update(tea.KeyPressMsg{Code: code})
		case panelQuery:
			m.queryeditor.Scroll(delta)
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
		if m.queryeditor.Click(x-left, y-top) && top > 0 && m.filterDemoCity() {
			target = panelMain
		}
	}
	m.focus(target)
	return tea.Batch(cmd, m.transition())
}
