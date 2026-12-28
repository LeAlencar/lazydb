package reporteditor

import (
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/theme"
	"github.com/lealencar/lazydb/internal/tui/components"
)

func (m *Model) View(width, height int) string {
	w, h := width-4, height-2
	title := "New report template"
	if m.draft.Replacing() {
		title = "Edit report template"
	}
	name := m.name
	name.SetWidth(w - 8)
	name.SetCursor(name.Position())
	nameLabel, sqlLabel := "  Name ", "> SQL"
	line := m.sql.Line()
	var selection render.SQLSelection
	if name.Focused() {
		nameLabel, sqlLabel, line = "> Name ", "  SQL", -1
	} else if a, b, ok := m.sql.Selection(); ok {
		selection = render.SQLSelection{StartLine: a.Row, StartCol: a.Col, EndLine: b.Row, EndCol: b.Col}
	}
	header, types := components.Title(sqlLabel)+"  {{name:type}}", components.Muted("text  int  bool  date  month")
	lines := []string{components.Title(components.Across(w, title, "Offline")),
		components.Title(nameLabel) + name.View(), components.Across(w, header, types)}
	if ansi.StringWidth(header+types)+2 > w {
		lines = append(lines, types)
	}
	status := []string{}
	if m.problem != "" {
		for _, s := range strings.Split(ansi.Hardwrap(m.problem, w, true), "\n") {
			status = append(status, lipgloss.NewStyle().Foreground(theme.Active.Error).Render(s))
		}
	} else if len(m.parsed.Parameters) == 1 {
		status = append(status, "Valid · 1 parameter")
	} else {
		status = append(status, fmt.Sprintf("Valid · %d parameters", len(m.parsed.Parameters)))
	}
	hint := "Tab switch field   Ctrl+P review   Esc cancel"
	if ansi.StringWidth(hint) > w {
		hint = "tab field  ^P review  esc"
	}
	sql, caret := render.EditorSQLSelection(m.sql.Value(), w, line, m.sql.Column(), selection)
	rows := max(1, h-len(lines)-len(status)-1)
	start := max(0, min(caret-rows/2, len(sql)-rows))
	lines = append(lines, sql[start:min(len(sql), start+rows)]...)
	for len(lines) < h-len(status)-1 {
		lines = append(lines, "")
	}
	lines = append(lines, status...)
	lines = append(lines, components.Title(hint))
	return components.Panel(width, height, true, strings.Join(lines, "\n"))
}
