package tui

import (
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/theme"
	"github.com/lealencar/lazydb/internal/tui/components"
)

// Keep the heading, status and exit key fixed while the selection changes.
// The field cursor is independent of the viewport, even across resizes.
func (m Model) quickLookRows() int { return max(1, min(m.height, 15)-8) }

func (m Model) quickLookView() string {
	d := m.dialog
	q := d.look
	w, rows := min(84, m.width)-4, m.quickLookRows()
	title := components.Title("Quick Look")
	scope := render.Cell(m.searchLabel())
	if m.production {
		title = lipgloss.NewStyle().Foreground(theme.Active.Error).Bold(theme.Bold).Render("PROD  ") + title
		scope = strings.TrimSpace(strings.TrimPrefix(scope, "PROD"))
	}
	if d.data != nil && m.activePanel == panelMain {
		scope = render.Cell(m.tableview.Schema() + "." + m.tableview.TableName())
	}
	if scope != "" && ansi.StringWidth(title+scope+q.kind)+6 <= w {
		title += components.Muted("  · " + scope)
	}
	status := components.Title(q.status)
	subject := ansi.Truncate(render.Cell(d.title), w-ansi.StringWidth(status)-2, "…")
	pos := ""
	if q.count > 0 {
		pos = fmt.Sprintf("%d/%d", d.offset+1, q.count)
	}
	lines := []string{
		components.Across(w, title, components.Title(q.kind)),
		components.Across(w, subject, status),
		components.Muted(components.Across(w, q.summary, pos)),
		"",
	}
	first := max(0, min(d.offset-rows/2, q.count-rows))
	for i := first; i < min(first+rows, q.count); i++ {
		name, value := q.field(i)
		lines = append(lines, quickLookLine(w, name, value, i == d.offset))
	}
	if q.note != "" {
		lines = append(lines, components.Muted(q.note))
	}
	for len(lines) < rows+5 {
		lines = append(lines, "")
	}
	hint := "Preview only"
	if q.count > 1 {
		hint = theme.Symbol("↑↓ fields", "j/k fields")
		if w >= 48 {
			hint += "   pgup/pgdn"
		}
	}
	if d.data != nil && m.cancelQuery != nil {
		hint = "^X cancel query"
	}
	lines = append(lines, components.Across(w, components.Muted(hint), components.Title("esc back")))

	// The inspector and editor may contain hidden fields, other rows or SQL.
	// Do not paint them even in the margins of a wide terminal.
	panel := components.Panel(w+4, rows+8, true, strings.Join(lines, "\n"))
	centered := lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, panel)
	return components.Surface(m.width, m.height, theme.Active.Bg, centered)
}

func quickLookLine(width int, name, value string, selected bool) string {
	labelWidth := min(28, (width-5)*2/5)
	label := ansi.Truncate(name, labelWidth, "…")
	label += strings.Repeat(" ", max(0, labelWidth-ansi.StringWidth(label)))
	value = ansi.Truncate(value, width-labelWidth-5, "…")
	divider := components.Muted(theme.Symbol(" │ ", " | "))
	if selected {
		line := components.Title(theme.Symbol("› ", "> ")+label) + divider + value
		return theme.Fill(line+strings.Repeat(" ", max(0, width-ansi.StringWidth(line))), theme.Active.Selected)
	}
	return "  " + components.Muted(label) + divider + value
}
