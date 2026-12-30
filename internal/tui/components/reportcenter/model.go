package reportcenter

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/rivo/uniseg"

	"github.com/lealencar/lazydb/internal/render"
)

type Model struct {
	data     Snapshot
	tab, row int
	filter   string
	matches  []*Item
	selected [sections]string
}

func (m *Model) SetData(data Snapshot) {
	m.data = data
	m.search()
}

func (m Model) Selected() *Item {
	if len(m.matches) == 0 {
		return nil
	}
	return m.matches[m.row]
}

// Match stable keys rather than positions. Inserting a newer receipt must
// never move the user's selection to a different export.
func (m *Model) search() {
	m.matches = nil
	m.row = 0
	words := strings.Fields(fold(m.filter))
	items := m.data[m.tab].items
outer:
	for i := range items {
		for _, word := range words {
			if !strings.Contains(items[i].search, word) {
				continue outer
			}
		}
		if items[i].key == m.selected[m.tab] {
			m.row = len(m.matches)
		}
		m.matches = append(m.matches, &items[i])
	}
	m.move(m.row)
}

func (m *Model) move(row int) {
	if len(m.matches) != 0 {
		m.row = max(0, min(row, len(m.matches)-1))
		m.selected[m.tab] = m.matches[m.row].key
	}
}

type Action int

const (
	None Action = iota
	Close
	Refresh
	Review
	Details
	Paths
)

func (m *Model) Update(msg tea.Msg, height int) Action {
	switch k := msg.(type) {
	case tea.PasteMsg:
		m.filter += render.Cell(k.Content)
		m.search()
	case tea.KeyPressMsg:
		switch k.String() {
		case "esc", "ctrl+k":
			return Close
		case "ctrl+r":
			return Refresh
		case "ctrl+p":
			if i := m.Selected(); i != nil && i.Receipt != nil && i.Receipt.HasPaths() {
				return Paths
			}
		case "ctrl+d", "enter":
			if i := m.Selected(); i != nil {
				if k.String() == "enter" && i.CanReview {
					return Review
				}
				return Details
			}
		case "tab", "right", "shift+tab", "left":
			delta := 1
			if k.String() == "left" || k.String() == "shift+tab" {
				delta = -1
			}
			m.tab = (m.tab + sections + delta) % sections
			m.search()
		case "up":
			m.move(m.row - 1)
		case "down":
			m.move(m.row + 1)
		case "pgup":
			m.move(m.row - pageSize(height))
		case "pgdown":
			m.move(m.row + pageSize(height))
		case "home":
			m.move(0)
		case "end":
			m.move(len(m.matches) - 1)
		case "ctrl+u":
			m.filter = ""
			m.search()
		case "backspace":
			last := 0
			for g := uniseg.NewGraphemes(m.filter); g.Next(); {
				last, _ = g.Positions()
			}
			m.filter = m.filter[:last]
			m.search()
		default:
			if k.Text != "" {
				m.filter += render.Cell(k.Text)
				m.search()
			}
		}
	}
	return None
}

func (i Item) heading(required int) string {
	if i.Report == "" {
		return i.title
	}
	template := "Template  " + i.Report
	if i.Receipt != nil && !i.Receipt.HasPaths() {
		template += " · summary only"
	} else if !i.CanReview {
		template += " · unavailable"
	} else if required > 0 {
		template += fmt.Sprintf(" · required masks %d", required)
	}
	return template
}

// Details is also available as a scrollable dialog for long names and
// wide sets of zero-based mask indexes.
func (i Item) Details(required int) []string {
	lines := []string{i.title}
	if i.Report != "" {
		lines = append(lines, i.heading(required))
	}
	return append(lines, i.details...)
}
