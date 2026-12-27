package connmanager

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/tui/components"
)

func opInput(text string, width int) string {
	return ansi.TruncateLeft(text, max(0, ansi.StringWidth(text)-width+2), "…") + components.Title("_")
}

func (p *opPicker) view(width, height int, name string) string {
	var lines []string
	switch {
	case p.ref != "":
		guard := "[ ]"
		if p.production {
			guard = "[x]"
		}
		lines = []string{components.Title("Review 1Password connection"), "Profile  " + render.Cell(strings.TrimSpace(name))}
		if p.manual {
			ref := ansi.Truncate(string(p.ref), 4*width, "…")
			lines = append(lines, ansi.Hardwrap(ref, width, true))
		} else {
			for i, label := range []string{"Vault", "Item ", "Field"} {
				choice := p.pages[i].selected()
				id := choice.ID
				if len(id) > width/3 {
					id = "…" + id[max(0, len(id)-6):]
				}
				title := ansi.Truncate(choice.Label, width-11-ansi.StringWidth(id), "…")
				lines = append(lines, components.Across(width, label+"    "+title, components.Muted(id)))
			}
			lines = append(lines, "")
		}
		lines = append(lines, components.Title(guard+" Production")+"  space toggle", "ctrl+y save and connect")
	case p.manual:
		lines = []string{
			components.Title("1Password  /  URL field"),
			"Type a public reference", components.Muted("op://vault/item/field"),
			opInput(p.input, width), "", "enter review   ctrl+u clear",
		}
	case len(p.pages) == 0:
		lines = []string{
			components.Title("1Password  /  URL field"),
			"Choose one field containing", "the complete database URL.",
			"", "enter browse vaults", "f2 manual op:// reference",
		}
	default:
		lines = p.listView(width, min(10, max(1, height-3)))
	}
	if p.problem != "" {
		lines = append(lines, components.Title(p.problem))
	}
	lines = append(lines, components.Muted("shift+tab back   esc cancel"))
	return strings.Join(lines, "\n")
}

func (p *opPicker) listView(width, rows int) []string {
	l := &p.pages[len(p.pages)-1]
	kind := [...]string{"Vault", "Item", "URL field"}[len(p.pages)-1]
	n := len(l.matches)
	pos := fmt.Sprintf("%d/%d", min(n, l.row+1), n)
	lines := []string{components.Across(width, components.Title("1Password  /  "+kind), pos)}
	action, hint := "enter retry", "f2 manual op://"
	switch {
	case p.request != nil:
		lines = append(lines, "Loading…")
		action = ""
	case len(l.all) == 0:
		if p.problem == "" {
			lines = append(lines, "No choices available")
		}
	default:
		hint += "    ^U clear"
		lines = append(lines, "Filter  "+opInput(l.filter, width-8))
		if n == 0 {
			lines = append(lines, "No matches")
			action = ""
			break
		}
		start := max(0, min(l.row-rows/2, n-rows))
		for i := start; i < min(n, start+rows); i++ {
			label := l.matches[i].Label
			if i == l.row {
				lines = append(lines, components.Title("> "+label))
			} else {
				lines = append(lines, "  "+label)
			}
		}
		// A full 26-character ID fits even at minimum width and lets
		// the user distinguish duplicate or clipped labels.
		lines = append(lines, components.Muted(l.selected().ID))
		action = "up/down move   enter select"
	}
	return append(lines, action, components.Muted(hint))
}
