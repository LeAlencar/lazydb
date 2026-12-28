package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/rivo/uniseg"

	"github.com/lealencar/lazydb/internal/render"
)

func (h *homeScreen) search(text string) {
	h.filter, h.row, h.note = text, 0, ""
	if text == "" {
		h.matches = h.items
		return
	}
	h.matches = nil
	term := strings.ToLower(text)
	for _, e := range h.items {
		label := e.client + " / " + e.title + " " + e.detail
		if e.production {
			label += " PROD"
		}
		if strings.Contains(strings.ToLower(label), term) {
			h.matches = append(h.matches, e)
		}
	}
}

func (m *Model) homeInput(msg tea.Msg) tea.Cmd {
	h := m.home
	// Never activate an invisible target while the resize message is up.
	if m.width < 32 || m.height < 12 {
		if k, ok := msg.(tea.KeyPressMsg); ok && k.String() == "ctrl+c" {
			return m.requestQuit()
		}
		return nil
	}
	key, text := "", ""
	switch v := msg.(type) {
	case tea.KeyPressMsg:
		key, text = v.String(), v.Text
	case tea.PasteMsg:
		text = v.Content
	case tea.MouseWheelMsg:
		if !m.mouseEnabled {
			return nil
		}
		switch v.Button {
		case tea.MouseWheelUp:
			key = "up"
		case tea.MouseWheelDown:
			key = "down"
		}
	case tea.MouseClickMsg:
		if m.mouseEnabled && v.Button == tea.MouseLeft && h.description == nil {
			return m.homeClick(v.X, v.Y)
		}
		return nil
	default:
		return nil
	}
	if key == "ctrl+c" {
		return m.requestQuit()
	}
	if h.description != nil {
		if key == "esc" || key == "enter" {
			h.description = nil
		} else {
			m.scrollDialog(h.description, key)
		}
		return nil
	}
	if h.filtering {
		switch key {
		case "esc":
			h.filtering = false
			h.search("")
			return nil
		case "ctrl+u":
			h.search("")
			return nil
		case "backspace":
			last := 0
			for g := uniseg.NewGraphemes(h.filter); g.Next(); {
				last, _ = g.Positions()
			}
			h.search(h.filter[:last])
			return nil
		case "up", "down", "pgup", "pgdown", "home", "end", "tab", "shift+tab", "left", "right", "enter", "ctrl+s":
			// Navigation keys also work while filtering.
		default:
			if text != "" {
				h.search(h.filter + render.Cell(text))
			}
			return nil
		}
	}
	layout := m.homeLayout()
	switch key {
	case "esc":
		if h.parent != nil {
			m.home = h.parent
			return nil
		}
		m.closeHome()
		return nil
	case "f", "p", "r":
		m.homeShortcut(key)
		return nil
	case "ctrl+s":
		m.starHomeClient()
		return nil
	case "q":
		return m.requestQuit()
	case "c":
		return m.chooseHome(homeItem{action: "connect"})
	case "s":
		return m.chooseHome(homeItem{action: "demo"})
	case "tab", "right":
		return m.homeSection(h.section + 1)
	case "shift+tab", "left":
		return m.homeSection(h.section - 1)
	case "/":
		h.filtering = true
	case "up", "k":
		h.row--
	case "down", "j":
		h.row++
	case "pgup":
		h.row -= layout.rows
	case "pgdown":
		h.row += layout.rows
	case "home":
		h.row = 0
	case "end":
		h.row = len(h.matches) - 1
	case "enter":
		if h.row < len(h.matches) {
			return m.chooseHome(h.matches[h.row])
		}
		return nil
	default:
		return nil
	}
	h.note = ""
	h.row = max(0, min(h.row, len(h.matches)-1))
	return nil
}

func (m *Model) homeClick(x, y int) tea.Cmd {
	h, l := m.home, m.homeLayout()
	x -= l.left
	if x < 0 || x >= l.width {
		return nil
	}
	if y >= l.tabs+1 && y <= l.tabs+l.summary {
		index := y - l.tabs - 1
		if l.summary == 1 {
			index = min(2, x/(l.width/3))
		}
		m.homeShortcut(string("fpr"[index]))
		return nil
	}
	switch y {
	case l.top:
		if x >= l.width-len("s Demo") {
			return m.chooseHome(homeItem{action: "demo"})
		}
		if x >= l.width-len(l.shortcuts) && x < l.width-len("  s Demo") {
			return m.chooseHome(homeItem{action: "connect"})
		}
	case l.tabs:
		_, hits := h.tabs(l.width)
		for _, hit := range hits {
			if x >= hit.start && x < hit.end {
				return m.homeSection(hit.index)
			}
		}
	case l.list - 1:
		h.filtering = true
	default:
		index := l.start + y - l.list
		if y >= l.list && y < l.list+l.rows && index < len(h.matches) {
			h.row = index
			return m.chooseHome(h.matches[index])
		}
	}
	return nil
}
