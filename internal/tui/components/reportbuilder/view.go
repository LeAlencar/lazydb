package reportbuilder

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/lealencar/lazydb/internal/tui/components"
)

func (m *Model) previewLines(width, height int) ([]string, int) {
	return strings.Split(ansi.Hardwrap(m.draft.SQL, width-4, true), "\n"), max(1, height-5)
}

func (m *Model) View(width, height int) string {
	w, h := width-4, height-2
	if m.stage == preview {
		sql, n := m.previewLines(width, height)
		first := min(m.offset, max(0, len(sql)-n))
		title := components.Across(w, "4/4 SQL preview", fmt.Sprintf("%d/%d", first+1, len(sql)))
		lines := append([]string{components.Title(title)}, sql[first:min(len(sql), first+n)]...)
		for len(lines) < h-2 {
			lines = append(lines, "")
		}
		lines = append(lines, components.Muted("Offline · no SQL will run"), components.Title("enter edit  shift+tab back"))
		return components.Panel(width, height, true, strings.Join(lines, "\n"))
	}
	title := []string{"1/4 Columns", "2/4 Filters", "3/4 Order"}[m.stage]
	hint := []string{"←/→ value or aggregate", "←/→ operator  t type", "←/→ ASC / DESC / off"}[m.stage]
	lines := []string{components.Title(components.Across(w, title, fmt.Sprintf("%d/%d", m.row+1, len(m.fields)))), m.table}
	n := max(1, h-6)
	first := max(0, min(m.row-n/2, len(m.fields)-n))
	for i := first; i < min(len(m.fields), first+n); i++ {
		f := m.fields[i]
		state := outputs[f.output]
		switch m.stage {
		case filters:
			state = types[f.kind]
			if f.operator != 0 {
				state = f.condition(i)
			}
		case ordering:
			state = "omitted"
			if f.output != 0 {
				state = outputs[f.output] + " " + directions[f.order]
			}
		}
		name := ansi.Truncate(f.name, max(1, w-4-ansi.StringWidth(state)), "…")
		line := components.Across(w-2, name, state)
		if i == m.row {
			line = components.Title("> " + line)
		} else {
			line = "  " + line
		}
		lines = append(lines, line)
	}
	for len(lines) < h-4 {
		lines = append(lines, "")
	}
	detail := m.fields[m.row].dataType
	if m.problem != "" {
		detail = components.Title(m.problem)
	}
	lines = append(lines, detail, components.Muted(hint), "tab next  shift+tab back", components.Title("^P preview  esc cancel"))
	return components.Panel(width, height, true, strings.Join(lines, "\n"))
}
