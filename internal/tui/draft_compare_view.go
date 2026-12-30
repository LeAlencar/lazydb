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

func (l draftLine) label() string {
	switch {
	case l.before == 0:
		return fmt.Sprintf("+%d", l.after)
	case l.after == 0:
		return fmt.Sprintf("-%d", l.before)
	default:
		return fmt.Sprintf(" %d/%d", l.before, l.after)
	}
}

func (p *resultComparison) draftPicker(w, h int) string {
	d := p.drafts
	width, page := w-2, h-6
	title, detail := "Choose Before", "B buffer · # retained run"
	if p.step == pickAfter {
		title, detail = "Choose After", "Before "+d.versions[d.before].label
	}
	pos := fmt.Sprintf("%d/%d", p.cursor+1, len(d.versions))
	v := d.versions[p.cursor]
	hint := "↑↓ move  enter select  V SQL"
	back := "⌫ back  esc close"
	switch {
	case d.cancel != nil:
		hint = "Loading saved SQL…"
	case d.historyLoaded:
		if p.step == pickBefore {
			detail = "B buffer · # run · H saved"
		} else {
			detail += " · H saved"
		}
	case d.historyEnabled:
		back = "H history  ⌫ back  esc close"
	}
	if p.warning != "" {
		hint = p.warning
	}
	lines := []string{components.Across(width, components.Title(title), pos), components.Muted(detail)}
	first := max(0, min(p.cursor-page/2, len(d.versions)-page))
	for i := first; i < min(len(d.versions), first+page); i++ {
		ver := d.versions[i]
		sql := render.Cell(fmt.Sprintf("%.256s", ver.Query))
		preview := ansi.Truncate(ver.label+"  "+sql, width-len(ver.status)-4, "…")
		line := components.Across(width-2, preview, ver.status)
		if i == p.cursor {
			line = components.Surface(width, 1, theme.Active.Selected, components.Title(theme.Symbol("› ", "> ")+line))
		} else {
			line = "  " + line
		}
		lines = append(lines, line)
	}
	lines = append(lines, components.Muted(render.Cell(fmt.Sprintf("%.256s", v.Query))))
	return strings.Join([]string{
		components.Bar(w, components.Title("Compare SQL drafts"), "This tab"),
		components.Surface(w, h-3, theme.Active.Sidebar, " "+strings.Join(lines, "\n ")),
		components.Bar(w, hint, ""), components.Bar(w, back, ""),
	}, "\n")
}

func (d *draftComparison) lineView(w, rows int) string {
	var lines []string
	first := max(0, min(d.line-rows/2, len(d.lines)-rows))
	for i := first; i < min(len(d.lines), first+rows); i++ {
		l := d.lines[i]
		text := l.label() + "  " + render.Cell(fmt.Sprintf("%.*s", w*4, l.text))
		if i == d.line {
			text = components.Surface(w-2, 1, theme.Active.Selected, components.Title(theme.Symbol("› ", "> ")+text))
		} else {
			text = "  " + text
			switch {
			case !l.changed():
				text = components.Muted(text)
			case l.before == 0:
				text = lipgloss.NewStyle().Foreground(theme.Active.Success).Render(text)
			default:
				text = lipgloss.NewStyle().Foreground(theme.Active.Warning).Render(text)
			}
		}
		lines = append(lines, text)
	}
	return components.Surface(w, rows, theme.Active.Sidebar, " "+strings.Join(lines, "\n "))
}

func (d *draftComparison) title() string {
	if len(d.changes) == 0 {
		return "Identical SQL"
	}
	if len(d.changes) == 1 {
		return "SQL · 1 change"
	}
	return fmt.Sprintf("SQL · %d changes", len(d.changes))
}

func (d *draftComparison) review(w, h int) string {
	a, b := d.versions[d.before], d.versions[d.after]
	action := "SQL only · ⌫ versions"
	if d.canCompare() {
		action = "r compare rows  ⌫ versions"
	}
	return strings.Join([]string{
		components.Bar(w, components.Title(d.title()), "esc close"),
		components.Bar(w, "Before "+a.label, a.status),
		components.Bar(w, "After "+b.label, b.status),
		d.lineView(w, h-5),
		components.Bar(w, "↑↓ lines  n/p diff  enter full", ""),
		components.Bar(w, action, ""),
	}, "\n")
}

// Keep at least nine rows for the compact results layout, including the
// truncation warning. In a short stack Tab expands SQL above a live summary.
const sideBySideDrafts = 112

func (d *draftComparison) sqlHeight(w, h int) int {
	if w >= sideBySideDrafts {
		return h
	}
	if d.focusSQL && h < 18 {
		return h - 3
	}
	return min(h/2, h-9)
}

func (d *draftComparison) resultSize(w, h int) (int, int) {
	if w >= sideBySideDrafts {
		return w / 2, h
	}
	return w, h - d.sqlHeight(w, h)
}

func (p *resultComparison) draftView(w, h int) string {
	d := p.drafts
	if p.step == pickBefore || p.step == pickAfter {
		return p.draftPicker(w, h)
	}
	if p.step == viewSQLDiff {
		return d.review(w, h)
	}
	rw, rh := d.resultSize(w, h)
	sw, sh := w, d.sqlHeight(w, h)
	if w >= sideBySideDrafts {
		sw = w - rw
	}
	target := "tab SQL"
	if d.focusSQL {
		target = "tab rows"
	}
	sql := components.Bar(sw, components.Title(d.title()), target) + "\n"
	if sh > 2 {
		hint := "n/p SQL diff   tab switch"
		if d.focusSQL {
			hint = "↑↓ lines  n/p diff  enter full"
		}
		sql += d.lineView(sw, sh-2) + "\n" + components.Bar(sw, hint, "")
	} else {
		sql += d.lineView(sw, 1)
	}
	if rh == 3 {
		scope := p.scope()
		if scope == "" {
			scope = "tab rows   esc close"
		}
		return strings.Join([]string{sql, components.Bar(w, d.pair(), ""), components.Bar(w, p.summary(w-2), ""), components.Bar(w, scope, "")}, "\n")
	}
	rows := p.changesView(rw, rh)
	if w >= sideBySideDrafts {
		return lipgloss.JoinHorizontal(lipgloss.Top, sql, rows)
	}
	return sql + "\n" + rows
}
