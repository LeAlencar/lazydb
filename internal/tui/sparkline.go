package tui

import (
	"fmt"

	"github.com/lealencar/lazydb/internal/render"
)

func (m *Model) toggleSparkline() {
	g := m.columnGrid()
	if g == nil || g.Detail() {
		return
	}
	if g.Sparkline != nil {
		g.Sparkline = nil
		return
	}
	_, col := g.Cursor()
	if col >= len(g.Data.Numeric) || !g.Data.Numeric[col] {
		m.notify("Sparkline", "Select a column with numeric values first.")
		return
	}
	p := &switcher{
		title: "Sparkline order", note: "Choose a unique number or date in grid order",
		sparklineSource: g.Data,
	}
	for _, i := range g.WindowColumns(m.width-m.leftWidth()-1, col) {
		if i != col {
			p.add(paletteEntry{title: render.Cell(g.Data.Columns[i]), detail: fmt.Sprintf("#%d", i+1), action: "sparkline-order", tab: i})
		}
	}
	if len(p.source) == 0 {
		m.notify("Sparkline", "Show a second column with ordered numbers or dates alongside the values.")
		return
	}
	m.picker = p
}

func (m *Model) showSparkline(order int) {
	g := m.columnGrid()
	if g == nil || g.Detail() {
		return
	}
	_, col := g.Cursor()
	g.Sparkline = &render.Sparkline{Value: col, Order: order}
	if m.activePanel == panelMain {
		g.Sparkline.Page = m.tableview.CurrentPage() + 1
	}
}
