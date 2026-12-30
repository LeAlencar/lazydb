package tui

import (
	"math"

	"github.com/lealencar/lazydb/internal/db"
)

var paneEditorShares = []int{0, 30, 50, 70}

// Only geometry belongs in a preset. In particular, a split can describe
// how to display two buffers but never which buffers to open.
type paneSettings struct {
	Explorer      float64 `json:"explorer_fraction"`
	SQL           float64 `json:"sql_fraction"`
	EditorPercent int     `json:"editor_percent"`
	Beside        bool    `json:"results_beside"`
	HideInspector bool    `json:"hide_inspector"`
}

type paneLayout struct {
	paneSettings
	Name         string  `json:"name"`
	Split        float64 `json:"split_fraction"`
	Collapsed    bool    `json:"collapsed"`
	ShowSQL      bool    `json:"show_sql"`
	ExpandSQL    bool    `json:"expand_sql"`
	HideExplorer bool    `json:"hide_explorer"`
	Zoomed       bool    `json:"zoomed"`
}

func (m Model) splitFraction() float64 {
	if m.split.fraction > 0 {
		return m.split.fraction
	}
	return 0.5
}

func (m Model) capturePanes(name string) paneLayout {
	p := paneLayout{
		paneSettings: m.panes, Name: name, Split: m.splitFraction(), Collapsed: m.split.collapsed,
		ShowSQL: m.showQuery, ExpandSQL: m.fullQuery, HideExplorer: m.hideExplorer, Zoomed: m.zoomed,
	}
	// Measure preferred sizes, not a spring frame or the zero size of a
	// hidden pane. Preserve applied fractions across temporary clamping.
	if p.Explorer == 0 {
		width := m.customWidth
		if width == 0 {
			width = m.sidebarWidth
		}
		if width == 0 {
			width = min(36, max(18, m.width/4))
		}
		p.Explorer = float64(width) / float64(max(68, m.width, width+34))
	}
	if p.SQL == 0 {
		height := max(19, m.height-2, m.customHeight+6)
		rows := m.customHeight
		if rows == 0 {
			rows = max(12, height*55/100)
		}
		p.SQL = float64(rows) / float64(height)
	}
	return p
}

// Do not call focus, selectBuffer or any execution path. If the preset
// hides the panel receiving keyboard input, keep that panel visible.
func (m *Model) applyPanes(p paneLayout) {
	m.customWidth, m.customHeight = 0, 0
	m.panes = p.paneSettings
	m.hideExplorer = p.HideExplorer && m.activePanel != panelSidebar
	m.showQuery = p.ShowSQL || m.activePanel == panelQuery
	m.fullQuery = p.ExpandSQL
	m.zoomed = p.Zoomed && m.activePanel != panelQuery
	m.split.fraction = p.Split
	m.split.collapsed = m.split.other != nil && p.Collapsed
	m.snapLayout()
}

func (m *Model) resetPanes() {
	m.applyPanes(paneLayout{Split: 0.5, ShowSQL: m.dsn == db.DemoDSN})
}

func paneSize(cells, total int, fraction float64) int {
	if fraction > 0 {
		return max(1, int(math.Round(float64(total)*fraction)))
	}
	return cells
}
