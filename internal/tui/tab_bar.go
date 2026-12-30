package tui

import (
	"strconv"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/theme"
	"github.com/lealencar/lazydb/internal/tui/components"
)

type tabHit struct{ start, end, index int }

func (m Model) engineName() string {
	return engineName(m.pool.Driver())
}

func engineName(driver string) string {
	if driver == "duckdb" {
		return "DuckDB"
	}
	return config.Connection{Driver: driver}.Engine().Name
}

func (m Model) readOnly() bool {
	return m.dsn == db.DemoDSN || m.pool != nil && readOnlyDriver(m.pool.Driver())
}

func readOnlyDriver(driver string) bool {
	return driver == "cockroachdb" || driver == "clickhouse" || driver == "duckdb"
}

func (m Model) workspaceBar() (string, []tabHit) {
	t := theme.Active
	left := components.Title(theme.Symbol(" ▞ lazydb  ", " lazydb  "))
	if m.production {
		left = lipgloss.NewStyle().Foreground(t.Error).Bold(true).Render(" PROD  ")
	}
	if len(m.tabs) == 1 {
		width := m.width - 1
		if m.width < 40 && !m.production {
			// Keep the qualified target at 32 columns by trimming the gaps.
			left = components.Title(theme.Symbol(" ▞ lazydb ", " lazydb ")) + m.indicator(true) + " "
			width = m.width
		} else {
			left += m.indicator(true) + "  "
		}
		room := width - ansi.StringWidth(left) - 4
		start := ansi.StringWidth(left)
		left += m.breadcrumbs(room)
		x := ansi.StringWidth(left) + 1
		left += " " + components.Title(" + ")
		right := m.statusbar.View()
		if m.pool != nil {
			engine := m.engineName()
			if m.readOnly() {
				engine += "   READ ONLY"
			}
			if right == "" {
				right = components.Muted(engine)
			} else if ansi.StringWidth(left+right+engine)+6 <= m.width {
				right += "   " + components.Muted(engine)
			}
		}
		return components.Surface(m.width, 1, t.Bar, components.Across(width, left, right)), []tabHit{{start, x - 1, m.current}, {x, x + 3, -1}}
	}
	// Reserve the new-tab button first. On compact terminals use the
	// palette hint's space for a second tab, including its activity.
	space := m.width - ansi.StringWidth(left) - 3
	if space >= 2*17+13 {
		space -= 13
	}
	count := min(len(m.tabs), max(2, space/17))
	if m.clientName != "" || m.tableview.TableName() != "" {
		// Reserve enough cells for both parts of the active identity.
		count = min(len(m.tabs), max(1, space/23))
	}
	if space/count < 6+len(strconv.Itoa(len(m.tabs))) {
		count = 1
	}
	start := min(max(0, m.current-count/2), len(m.tabs)-count)
	var hits []tabHit
	for i := start; i < start+count; i++ {
		w := m.tabs[i]
		x := ansi.StringWidth(left)
		active := i == m.current
		prefix := " "
		if active {
			prefix = theme.Symbol("›", ">")
		}
		prefix += strconv.Itoa(i + 1)
		if w.production {
			prefix += "P"
		}
		// Account for the indicator, inner padding and gap between tabs.
		room := min(22, space/count-ansi.StringWidth(prefix)-4)
		label := prefix + " " + w.breadcrumbs(room) + " "
		if active {
			label = lipgloss.NewStyle().Background(t.Selected).Foreground(t.Fg).Bold(theme.Bold).Render(label)
		} else {
			label = components.Muted(label)
		}
		left += w.indicator(active) + label
		hits = append(hits, tabHit{x, ansi.StringWidth(left), i})
		left += " "
	}
	x := ansi.StringWidth(left)
	left += components.Title(" + ")
	hits = append(hits, tabHit{x, x + 3, -1})
	right := components.Title("^K") + " Palette "
	status := m.statusbar.View()
	if ansi.StringWidth(left+status+right)+5 <= m.width {
		right = status + "   " + right
	}
	return components.Surface(m.width, 1, t.Bar, components.Across(m.width, left, right)), hits
}
