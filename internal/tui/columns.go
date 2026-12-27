package tui

import (
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/rivo/uniseg"
	"github.com/sahilm/fuzzy"

	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/theme"
	"github.com/lealencar/lazydb/internal/tui/components"
	"github.com/lealencar/lazydb/internal/tui/components/grid"
)

// The picker owns a draft. Search hits are slots in that draft, never names
// or positions in the underlying result. Esc discards the entire draft.
type columnPicker struct {
	source          *db.QueryResult
	order           []render.Column
	labels          []string
	matches         []int
	row, shown, pin int
	filter, warning string
	resetOrder      bool
}

// Record navigation also applies to the read-only Columns and Indexes grids.
func (m Model) activeGrid() *grid.Model {
	if m.activePanel == panelMain {
		return m.tableview.ActiveGrid()
	}
	return m.columnGrid()
}

func (m Model) columnGrid() *grid.Model {
	switch m.activePanel {
	case panelMain:
		return m.tableview.ColumnGrid()
	case panelQuery:
		return m.queryeditor.ColumnGrid()
	}
	return nil
}

func (m *Model) openColumns() {
	g := m.columnGrid()
	if g == nil {
		return
	}
	p := &columnPicker{source: g.Data, order: g.ColumnOrder(), pin: g.Pinned(), shown: g.ColumnCount()}
	p.labels = make([]string, len(p.order))
	_, col := g.Cursor()
	for i, name := range g.Data.Columns {
		p.labels[i] = render.Cell(name)
		if p.order[i].Index == col {
			p.row = i
		}
	}
	m.drag, m.columns = noDivider, p
}

func (p *columnPicker) Len() int            { return len(p.order) }
func (p *columnPicker) String(i int) string { return p.labels[p.order[i].Index] }

func (p *columnPicker) count() int {
	if p.filter == "" {
		return len(p.order)
	}
	return len(p.matches)
}

func (p *columnPicker) slot(row int) int {
	if p.filter == "" {
		return row
	}
	if len(p.matches) == 0 {
		return -1
	}
	return p.matches[row]
}

func (p *columnPicker) search(term string) {
	pos := p.slot(p.row)
	p.filter, p.row, p.matches, p.warning = term, 0, nil, ""
	if term == "" {
		p.row = max(0, pos)
		return
	}
	for _, hit := range fuzzy.FindFrom(term, p) {
		p.matches = append(p.matches, hit.Index)
	}
}

func (p *columnPicker) selectRow(row int) {
	p.row = max(0, min(row, p.count()-1))
	p.warning = ""
}

func (p *columnPicker) toggle() {
	i := p.slot(p.row)
	if i < 0 {
		return
	}
	if p.order[i].Hidden {
		p.shown++
	} else if p.shown == 1 {
		p.warning = "Keep one column visible"
		return
	} else {
		p.shown--
	}
	p.order[i].Hidden = !p.order[i].Hidden
	p.warning = ""
}

func (p *columnPicker) move(delta int) {
	i := p.slot(p.row)
	if i < 0 {
		return
	}
	// Expose the destination and its neighbors, even for a single search hit.
	p.search("")
	p.selectRow(i + delta)
	slot := p.order[i]
	p.order = slices.Delete(p.order, i, i+1)
	p.order = slices.Insert(p.order, p.row, slot)
}

func (p *columnPicker) reset() {
	p.search("")
	p.row = p.order[p.row].Index
	for i := range p.order {
		p.order[i] = render.Column{Index: i}
	}
	p.shown = len(p.order)
	p.resetOrder = true
}

func (m *Model) resizeColumn(delta int) {
	p := m.columns
	i := p.slot(p.row)
	if i < 0 {
		return
	}
	c := &p.order[i]
	p.warning = ""
	if delta == 0 {
		c.Width = 0
		return
	}
	if c.Width == 0 {
		// Measure the draft, including any earlier reset or width changes.
		preview := m.columnGrid().Grid
		preview.Arrange(p.order)
		c.Width = preview.ColumnWidth(m.width-m.leftWidth()-1, c.Index)
	}
	c.Width = render.BoundColumnWidth(c.Width + delta)
}

// A hidden choice keeps the current column if possible. Otherwise prefer
// the next visible field, falling back to the preceding field at the end.
func (p *columnPicker) target(slot, current int) int {
	if !p.order[slot].Hidden {
		return p.order[slot].Index
	}
	last, reached := -1, false
	for _, field := range p.order {
		reached = reached || field.Index == current
		if field.Hidden {
			continue
		}
		if reached {
			return field.Index
		}
		last = field.Index
	}
	return last
}

func (m *Model) applyColumns() {
	p := m.columns
	i := p.slot(p.row)
	if i < 0 {
		return
	}
	g := m.columnGrid()
	_, current := g.Cursor()
	changed := p.resetOrder || !slices.Equal(g.ColumnOrder(), p.order)
	if changed {
		g.Arrange(p.order)
	}
	g.JumpColumn(p.target(i, current))
	m.columns = nil
	if changed && m.activePanel == panelMain {
		m.saveTableLayout()
	}
}

func (m *Model) columnKey(key tea.KeyPressMsg) {
	p := m.columns
	switch key.String() {
	case "esc", "f7":
		m.columns = nil
	case "enter":
		m.applyColumns()
	case "up":
		p.selectRow(p.row - 1)
	case "down":
		p.selectRow(p.row + 1)
	case "pgup", "pgdown":
		_, _, _, n := m.columnWindow()
		if key.String() == "pgup" {
			n = -n
		}
		p.selectRow(p.row + n)
	case "home":
		p.selectRow(0)
	case "end":
		p.selectRow(p.count() - 1)
	case "space":
		p.toggle()
	case "left":
		p.move(-1)
	case "right":
		p.move(1)
	case "ctrl+left":
		p.move(-len(p.order))
	case "ctrl+right":
		p.move(len(p.order))
	case "shift+left":
		m.resizeColumn(-2)
	case "shift+right":
		m.resizeColumn(2)
	case "ctrl+a":
		m.resizeColumn(0)
	case "ctrl+r":
		p.reset()
	case "ctrl+u":
		p.search("")
	case "backspace":
		last := 0
		for clusters := uniseg.NewGraphemes(p.filter); clusters.Next(); {
			last, _ = clusters.Positions()
		}
		p.search(p.filter[:last])
	default:
		if key.Text != "" {
			p.search(p.filter + render.Cell(key.Text))
		}
	}
}

// Use the same centered list and row bounds for rendering and mouse input.
// Filtering keeps the dialog height stable and the selected result in view.
func (m Model) columnWindow() (w, h, first, rows int) {
	p := m.columns
	w = min(68, m.width-2)
	chrome := 7 // borders, title, search and three hint lines
	if w < 58 {
		chrome++
	}
	rows = max(1, min(10, max(3, len(p.order)), m.height-2-chrome))
	h = rows + chrome
	first = max(0, min(p.row-rows/2, p.count()-rows))
	return
}

func (m *Model) columnMouse(event tea.MouseMsg) {
	p := m.columns
	e := event.Mouse()
	switch event.(type) {
	case tea.MouseWheelMsg:
		switch e.Button {
		case tea.MouseWheelUp:
			p.selectRow(p.row - 1)
		case tea.MouseWheelDown:
			p.selectRow(p.row + 1)
		}
	case tea.MouseClickMsg:
		if e.Button != tea.MouseLeft {
			return
		}
		w, h, first, n := m.columnWindow()
		x, y := e.X-(m.width-w)/2, e.Y-(m.height-h)/2
		if x < 0 || x >= w || y < 0 || y >= h {
			m.columns = nil
			return
		}
		row := y - 3
		if row >= 0 && row < n && first+row < p.count() && x >= 2 && x < w-2 {
			p.selectRow(first + row)
			if x < 7 {
				p.toggle()
			} else {
				m.applyColumns()
			}
		}
	}
}

func (m Model) columnView(background string) string {
	p := m.columns
	w, h, first, n := m.columnWindow()
	width := w - 4
	t := theme.Active
	title := "Columns"
	if w >= 44 {
		if m.activePanel == panelQuery {
			title += " · Results"
		} else {
			title += " · Data"
		}
	}
	shown := fmt.Sprintf("%d/%d shown", p.shown, len(p.order))
	lines := []string{components.Across(width, components.Title(title), components.Muted(shown))}
	pos := fmt.Sprintf("%d/%d", min(p.row+1, p.count()), p.count())
	room := width - len(pos) - 5
	query := ansi.TruncateLeft(p.filter, ansi.StringWidth(p.filter)-room+2, "…") + components.Title(theme.Symbol("▏", "_"))
	if p.filter == "" {
		query += components.Muted(ansi.Truncate("Search columns", room, "…"))
	}
	search := components.Across(width, components.Title("/ ")+query, components.Muted(pos))
	if p.warning != "" {
		search = lipgloss.NewStyle().Foreground(t.Warning).Render(p.warning)
	}
	lines = append(lines, search)
	for row := first; row < min(first+n, p.count()); row++ {
		i := p.slot(row)
		c := p.order[i]
		name := p.String(i)
		if name == "" {
			name = "(unnamed)"
		}
		detail := fmt.Sprintf("#%d", c.Index+1)
		if c.Index == p.pin {
			detail = theme.Symbol("◆ ", "* ") + detail
		}
		if c.Width != 0 {
			if width-ansi.StringWidth(detail) < 22 {
				detail = fmt.Sprintf("%d  %s", c.Width, detail)
			} else {
				detail = fmt.Sprintf("%d cells  %s", c.Width, detail)
			}
		}
		mark := theme.Symbol("[✓] ", "[x] ")
		style := lipgloss.NewStyle().Foreground(t.Fg)
		if c.Hidden {
			mark = "[ ] "
			style = style.Foreground(t.Muted)
		}
		lead := "  "
		if row == p.row {
			lead = theme.Symbol("› ", "> ")
			style = style.Foreground(t.Primary).Background(t.Selected).Bold(theme.Bold)
		}
		name = ansi.Truncate(name, width-8-ansi.StringWidth(detail), "…")
		lines = append(lines, style.Render(components.Across(width, lead+mark+name, detail)))
	}
	if p.count() == 0 {
		lines = append(lines, components.Muted("No matches · ^U clear"))
	}
	for len(lines) < n+2 {
		lines = append(lines, "")
	}
	apply, toggle := "jump", "hide"
	if i := p.slot(p.row); i >= 0 && p.order[i].Hidden {
		apply, toggle = "apply", "show"
	}
	movement := theme.Symbol("↑↓ select   ←→ move", "up/down  <-/-> move")
	if w < 58 {
		lines = append(lines,
			components.Muted(movement),
			components.Muted(theme.Symbol("shift+←/→ width   ^A auto", "shift+<> width  ^A auto")),
			components.Muted("space "+toggle+"  ctrl+r reset"),
			components.Muted("enter "+apply+"   esc cancel"))
	} else {
		lines = append(lines,
			components.Muted(movement+"   space hide/show   ctrl+r reset"),
			components.Muted(theme.Symbol("shift+←/→ width", "shift+left/right width")+"   ctrl+a auto width"),
			components.Muted("enter "+apply+"   esc cancel   ctrl+u clear search"))
	}
	return overlay(background, components.Panel(w, h, true, strings.Join(lines, "\n")), m.width, m.height, w, h)
}
