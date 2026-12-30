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

func (r *reportFlow) hint() string {
	switch r.stage {
	case reviewingPreview:
		return "^Y preview  tab edit  esc"
	case reviewingExport:
		if len(r.plan.review.Suggestions) > 0 {
			return "^Y save  a suggested  tab"
		}
		return "^Y export  tab edit  esc"
	default:
		return "esc / ctrl+x cancel"
	}
}

// Use the whole pane for the report. The editor, its unmasked results
// and the underlying table stay out of the report view.
func (m Model) reportView() string {
	w, h := m.width-4, m.height-3
	r := m.dialog.report
	bar, _ := m.workspaceBar()
	if r.stage != editingReport && r.stage != reportSample {
		return m.dialogView(bar + "\n" + components.Surface(m.width, m.height-1, theme.Active.Bg, ""))
	}
	title := "Saved report"
	if r.stage == reportSample {
		title = "Sample"
	}
	lines := []string{components.Title(title + "  " + r.name), "Target  " + r.target.label}
	if r.stage == reportSample {
		data := r.sample.Data
		status := "complete"
		if data.Truncated {
			status = "truncated"
		}
		scope := fmt.Sprintf("%d/%d rows · %s", len(data.Rows), reportSampleLimit, status)
		position := r.sample.Position()
		if r.sample.Detail() {
			position = "enter return to grid"
		}
		lines = append(lines, "Masks   "+r.plan.masks, components.Across(w, components.Title(scope), components.Muted(position)))
		if r.chart != nil {
			lines = append(lines, r.chart.view(w, h-6)...)
			return bar + "\n" + components.Panel(m.width, m.height-1, true, strings.Join(lines, "\n"))
		}
		lines = append(lines, strings.Split(r.sample.View(w, h-6), "\n")...)
		for len(lines) < h-2 {
			lines = append(lines, "")
		}
		hint := "e export  tab edit  esc"
		if r.sampleChart("bar", 0) != nil {
			hint = "e export  c chart  tab edit"
		}
		lines = append(lines, "Export reruns for all rows", components.Muted(components.Across(w, hint, "arrows move  i cell  enter record")))
	} else {
		lines = append(lines, m.reportFields(w, h-2)...)
	}
	return bar + "\n" + components.Panel(m.width, m.height-1, true, strings.Join(lines, "\n"))
}

func (m Model) reportFields(w, h int) []string {
	d := m.dialog
	r := d.report
	scope := fmt.Sprintf("Sample ≤%d · export all rows", reportSampleLimit)
	position := fmt.Sprintf("%d/%d", r.field+1, len(r.fields))
	lines := []string{components.Across(w, scope, position)}
	rows := h - 5
	first := max(0, min(r.field-rows/2, len(r.fields)-rows))
	for i := first; i < min(len(r.fields), first+rows); i++ {
		f := r.fields[i]
		if i == r.field {
			in := d.input
			in.SetWidth(w - 3)
			in.SetCursor(in.Position())
			lines = append(lines, components.Title("  "+f.label), components.Title("> ")+in.View())
			continue
		}
		value := render.Cell(f.value)
		if value == "" {
			value = components.Muted(f.placeholder)
			if f.emptyText {
				value = "empty text"
			}
		}
		lines = append(lines, "  "+f.label+"  "+value)
	}
	if r.problem != "" {
		lines = append(lines, lipgloss.NewStyle().Foreground(theme.Active.Error).Render(r.problem))
	} else {
		lines = append(lines, components.Muted("Tab / shift+tab move"))
	}
	for len(lines) < h-2 {
		lines = append(lines, "")
	}
	hint := "Ctrl+P review sample   Enter next   Esc cancel"
	if ansi.StringWidth(hint) > w {
		hint = "^P review  enter next  esc"
	}
	lines = append(lines, components.Muted("Use new files or leave blank"), components.Title(hint))
	return lines
}
