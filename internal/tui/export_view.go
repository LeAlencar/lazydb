package tui

import (
	"fmt"
	"strconv"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/export"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/theme"
	"github.com/lealencar/lazydb/internal/tui/components"
	"github.com/lealencar/lazydb/internal/tui/components/tableview"
)

func (e *exportDraft) rowRange(n, width int) string {
	if e.full {
		return "All matching rows"
	}
	status := "complete"
	if e.partial {
		status = "partial"
	}
	if n == 0 {
		return "0 rows  " + status
	}
	first := max(0, e.page-1)*tableview.PageSize + 1
	bounds := fmt.Sprintf("%d–%d", first, first+n-1)
	line := bounds + "  " + db.RowCountLabel(n) + "  " + status
	if ansi.StringWidth(line) > width {
		line = bounds + " " + db.RowCountLabel(n) + " " + status
	}
	if ansi.StringWidth(line) > width {
		return status + " " + bounds
	}
	return line
}

func (e *exportDraft) scope() string {
	if e.rerunning() {
		return "Rerun SQL · read-only"
	}
	if e.full {
		return "Full table · read-only"
	}
	if e.page > 0 {
		if e.read == nil {
			return fmt.Sprintf("Snapshot only · page %d", e.page)
		}
		return fmt.Sprintf("Snapshot · page %d", e.page)
	}
	if e.rerun == nil || e.step == exportReview {
		return "Loaded snapshot only"
	}
	return "Snapshot · loaded rows"
}

func (e *exportDraft) fieldScope() string {
	hidden := len(e.hidden) - len(e.visible)
	if e.all {
		if hidden > 0 {
			return fmt.Sprintf("All incl. %d hidden", hidden)
		}
		return "All · source order"
	}
	if hidden > 0 {
		return fmt.Sprintf("Visible · %d hidden", hidden)
	}
	return "Visible · display order"
}

func (d *dialog) exportColumns() []string {
	if r := d.export.rerun; r != nil {
		return r.columns
	}
	return d.data.Columns
}

func (e *exportDraft) criteriaLabel() string {
	var parts []string
	if n := len(e.criteria.Filters); n == 1 {
		parts = append(parts, "1 filter")
	} else if n > 1 {
		parts = append(parts, fmt.Sprintf("%d filters", n))
	}
	if e.criteria.Sort != "" {
		direction := " ASC"
		if e.criteria.Desc {
			direction = " DESC"
		}
		parts = append(parts, "Sort "+strconv.Quote(e.criteria.Sort)+direction)
	}
	return strings.Join(parts, " · ")
}

// Reserve space for source, scope and the confirmation key even at 32×12.
// Long paths and labels wrap in the review and remain keyboard accessible.
func (m Model) exportList(fields []export.Field) (lines []string, n, last int) {
	d, e := m.dialog, m.dialog.export
	width := min(m.width-2, 88) - 4
	height := min(m.height-2, 20)
	if e.step == exportMasks {
		n = max(1, min(len(fields), height-6))
		return nil, n, len(fields) - 1
	}
	add := func(line string) {
		lines = append(lines, strings.Split(ansi.Hardwrap(line, max(1, width), true), "\n")...)
	}
	if e.rerunning() {
		add("Target  " + e.rerun.target.label)
		add("Rerun original SQL · data may change")
		for _, line := range strings.Split(e.rerun.sql, "\n") {
			add(render.Cell(line))
		}
	}
	add("To " + strconv.Quote(d.input.Value()))
	for _, field := range fields {
		label := fmt.Sprintf("#%d ", field.Index+1)
		if field.Mask {
			label += "[MASK] "
		}
		if e.hidden[field.Index] {
			label += "[hidden] "
		}
		label += strconv.Quote(d.exportColumns()[field.Index])
		if reason := e.reasons[field.Index]; reason != "" && !field.Mask {
			label += " · suggested (" + reason + ")"
		}
		add(label)
	}
	if !e.rerunning() {
		add(e.source + " · " + m.statusbar.Connection())
	}
	if criteria := e.criteriaLabel(); criteria != "" {
		add(criteria)
	}
	if !e.canRead() {
		add(e.unavailable)
	}
	n = max(1, min(len(lines), height-8))
	return lines, n, len(lines) - n
}

func (m Model) exportView(background string) string {
	d, e := m.dialog, m.dialog.export
	w := min(m.width-2, 88)
	width := w - 4
	fields := e.fields()
	masked, suggested := 0, 0
	for _, f := range fields {
		if f.Mask {
			masked++
		} else if e.reasons[f.Index] != "" {
			suggested++
		}
	}
	if e.step != exportPath {
		// Keep the underlying grid and editor out of the mask review.
		background = components.Surface(m.width, m.height, theme.Active.Bg, "")
	}
	title := d.title
	if e.step == exportReview {
		title = "Review " + strings.ToUpper(e.format)
	} else if e.step == exportMasks {
		title = "Mask fields"
	}
	if m.production {
		title = "PROD " + title
	}
	header := title + " · " + e.source
	if ansi.StringWidth(header) > width {
		// Prioritize the actual source over the dialog title on small screens.
		format := strings.ToUpper(e.format)
		if format == "MARKDOWN" {
			format = "MD"
		}
		header = format + " · " + e.source
		if m.production {
			header = "PROD " + header
		}
	}
	body := []string{components.Title(header)}
	rangeLine := e.rowRange(len(d.data.Rows), width)
	if e.partial && !e.full {
		rangeLine = lipgloss.NewStyle().Foreground(theme.Active.Warning).Render(rangeLine)
	}
	switch e.step {
	case exportPath:
		scope, hint := e.scope(), e.unavailable
		if e.rerun != nil {
			hint = "F2 rerun original SQL"
			if e.full {
				hint = "F2 return to snapshot"
			}
		} else if e.read != nil {
			hint = "F2 full read-only export"
			if e.full {
				hint = "New query · F2 snapshot"
			}
		}
		alternate := "switch to all source fields"
		if e.all {
			alternate = "switch to visible fields"
		}
		masks := fmt.Sprintf("F4 Masks · %d of %d", masked, len(fields))
		if suggested > 0 {
			masks = fmt.Sprintf("F4 Masks %d/%d · %d suggested", masked, len(fields), suggested)
		}
		body = append(body, rangeLine, scope, components.Muted(hint),
			components.Across(width, "F3 "+e.fieldScope(), components.Muted(alternate)),
			masks)
		if m.height >= 16 {
			if criteria := e.criteriaLabel(); criteria != "" {
				body = append(body, criteria)
			}
			body = append(body, "", components.Muted("New file only · existing files are protected"))
		}
		in := d.input
		in.SetWidth(width - 3)
		in.SetCursor(in.Position())
		body = append(body, components.Title("> ")+in.View(), components.Muted("enter review   esc cancel"))
	case exportMasks:
		_, n, last := m.exportList(fields)
		start := max(0, min(d.offset-n/2, len(fields)-n))
		body = append(body, components.Muted(components.Across(width, "Mask as [REDACTED]", fmt.Sprintf("%d/%d", d.offset+1, last+1))))
		for i := start; i < start+n; i++ {
			f := fields[i]
			tick := "[ ]"
			if f.Mask {
				tick = "[x]"
			}
			label := render.Cell(d.exportColumns()[f.Index])
			if reason := e.reasons[f.Index]; reason != "" && !f.Mask {
				label = "[" + reason + "?] " + label
			}
			label = fmt.Sprintf("%s #%d %s", tick, f.Index+1, label)
			if i == d.offset {
				label = components.Title("> " + label)
			} else {
				label = "  " + label
			}
			body = append(body, label)
		}
		done := "enter OK  p profile  esc"
		if suggested > 0 {
			done = components.Across(width, "a mask suggested  enter OK", "p profile")
		}
		body = append(body, components.Muted(theme.Symbol("↑↓ select   space toggle", "up/down move  space toggle")), components.Muted(done))
	case exportReview:
		lines, n, last := m.exportList(fields)
		start := min(d.offset, last)
		scope := e.fieldScope()
		maskCount := fmt.Sprintf("%d masked", masked)
		if ansi.StringWidth(scope+maskCount)+2 > width {
			scope = fmt.Sprintf("Visible %d/%d", len(fields), len(e.hidden))
			if e.all {
				scope = fmt.Sprintf("All %d", len(fields))
				if n := len(e.hidden) - len(e.visible); n != 0 {
					scope = fmt.Sprintf("All +%d hidden", n)
				}
			}
		}
		body = append(body, rangeLine, e.scope(), components.Across(width, scope, maskCount))
		body = append(body, lines[start:start+n]...)
		key := "ctrl+y save snapshot"
		if e.rerunning() {
			key = "ctrl+y rerun SQL + save"
		} else if e.full {
			key = "ctrl+y read all + save"
		}
		position := fmt.Sprintf("%s %d/%d", theme.Symbol("↑↓", "up/down"), start+1, last+1)
		hint := components.Across(width, theme.Symbol("← back  esc", "left  esc"), position)
		if suggested > 0 {
			hint = components.Across(width, "a mask suggested  F4 edit", position)
		}
		body = append(body, components.Muted(hint), components.Title(key))
	}
	h := len(body) + 2
	return overlay(background, components.Panel(w, h, true, strings.Join(body, "\n")), m.width, m.height, w, h)
}
