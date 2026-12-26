package tui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/theme"
	"github.com/lealencar/lazydb/internal/tui/components"
)

type switcher struct {
	filter string
	row    int
}

func (m *Model) workspaceKey(k tea.KeyPressMsg) (tea.Cmd, bool) {
	key := k.String()
	if m.confirming {
		m.confirming = false
		if key == "y" {
			m.closeCurrent()
		}
		return nil, true
	}
	if m.picker != nil {
		switch key {
		case "esc", "ctrl+k":
			m.picker = nil
		case "up":
			m.picker.row = max(0, m.picker.row-1)
		case "down":
			m.picker.row = max(0, min(len(m.matches())-1, m.picker.row+1))
		case "enter":
			if entries := m.matches(); m.picker.row < len(entries) {
				return m.chooseEntry(entries[m.picker.row]), true
			}
		case "ctrl+u":
			m.picker.filter = ""
			m.picker.row = 0
		case "backspace":
			r := []rune(m.picker.filter)
			m.picker.filter = string(r[:max(0, len(r)-1)])
			m.picker.row = 0
		default:
			if k.Text != "" {
				m.picker.filter += render.Cell(k.Text)
				m.picker.row = 0
			}
		}
		return nil, true
	}
	if !m.prefix {
		switch key {
		case "ctrl+b":
			m.prefix = true
			return nil, true
		case "ctrl+k":
			m.picker = &switcher{row: m.current}
			return nil, true
		}
		return nil, false
	}
	m.prefix = false
	switch key {
	case "?":
		m.showHelp = true
		m.helpOffset = 0
	case "w", "g":
		m.picker = &switcher{row: m.current}
	case "c":
		return m.openConnection(m.dsn), true
	case "n":
		m.activate((m.current + 1) % len(m.tabs))
	case "p":
		m.activate((m.current + len(m.tabs) - 1) % len(m.tabs))
	case "x":
		m.confirming = len(m.tabs) > 1
	case "z":
		return m.toggleZoom(), true
	case "b":
		return m.toggleExplorer(), true
	case "h", "j", "k", "l", "up", "down", "left", "right":
		return m.move(key), true
	case "r":
		m.customHeight, m.customWidth = 0, 0
		return m.transition(), true
	default:
		if len(key) == 1 && key[0] >= '1' && key[0] <= '9' {
			m.activate(int(key[0] - '1'))
		}
	}
	return nil, true
}

const (
	newTabEntry  = -1
	connectEntry = -2
)

func (m *Model) chooseEntry(id int) tea.Cmd {
	m.picker = nil
	switch id {
	case newTabEntry:
		return m.openConnection(m.dsn)
	case connectEntry:
		return m.connections()
	default:
		m.activate(id)
		return nil
	}
}

func (m Model) matches() []int {
	var entries []int
	q := strings.ToLower(m.picker.filter)
	for i, tab := range m.tabs {
		name := fmt.Sprintf("%d %s %s %s", i+1, tab.title(), tab.statusbar.Connection(), tab.tableview.Schema())
		if strings.Contains(strings.ToLower(name), q) {
			entries = append(entries, i)
		}
	}
	if strings.Contains("new tab", q) {
		entries = append(entries, newTabEntry)
	}
	if strings.Contains("connect to database", q) {
		entries = append(entries, connectEntry)
	}
	return entries
}

func (m Model) switcherSize() (w, h, first int, entries []int) {
	entries = m.matches()
	w = min(68, m.width-2)
	h = min(m.height-2, min(9, max(3, len(entries)))+5)
	first = max(0, min(m.picker.row-(h-5)/2, len(entries)-(h-5)))
	return
}

func (m Model) switcherView(background string) string {
	w, h, start, entries := m.switcherSize()
	t := theme.Active
	query := m.picker.filter + components.Title("▏")
	if m.picker.filter == "" {
		query += components.Muted("Filter by database, host or table")
	}
	lines := []string{components.Title("Jump to workspace"), components.Title("/ ") + query}
	for j := start; j < min(start+h-5, len(entries)); j++ {
		id := entries[j]
		title, detail, icon := "New tab", "ctrl+b c", components.Title("+")
		switch id {
		case connectEntry:
			title, detail, icon = "Connect to database", "c", components.Title("→")
		case newTabEntry:
		default:
			tab := m.tabs[id]
			title, detail, icon = fmt.Sprintf("%d  %s", id+1, tab.title()), tab.statusbar.Connection(), tab.indicator()
			if id == m.current {
				title += "  •"
			}
		}
		line := components.Across(w-9, title, detail)
		style := lipgloss.NewStyle().Width(w - 7).Foreground(t.Fg)
		if j == m.picker.row {
			style = style.Bold(true).Background(t.Selected)
			line = "› " + line
		} else {
			line = "  " + line
		}
		lines = append(lines, icon+" "+style.Render(line))
	}
	if len(entries) == 0 {
		lines = append(lines, components.Muted("No matching workspace"))
	}
	for len(lines) < h-3 {
		lines = append(lines, "")
	}
	lines = append(lines, components.Muted(ansi.Truncate("↑↓ move   enter switch   esc close", w-4, "…")))
	dialog := components.Panel(w, h, true, strings.Join(lines, "\n"))
	background = lipgloss.NewStyle().Foreground(t.Border).Render(ansi.Strip(background))
	return lipgloss.NewCompositor(lipgloss.NewLayer(background), lipgloss.NewLayer(dialog).X((m.width-w)/2).Y((m.height-h)/2).Z(1)).Render()
}
