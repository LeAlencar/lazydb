package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/lealencar/lazydb/internal/export"
	"github.com/lealencar/lazydb/internal/render"
)

// Use the current export scope. Hidden fields become eligible
// only when included explicitly, and manual selections survive "accept all".
func (e *exportDraft) acceptSuggestions(fields []export.Field) {
	for _, field := range fields {
		if e.reasons[field.Index] != "" {
			e.masked[field.Index] = true
		}
	}
}

func maskedPositions(indexes []int) string {
	positions := make([]string, len(indexes))
	for i, index := range indexes {
		positions[i] = fmt.Sprintf("#%d", index+1)
	}
	return "Masked columns  " + strings.Join(positions, ", ")
}

func (d *dialog) exportMaskReceipt(fields []export.Field) {
	var masked []int
	for _, field := range fields {
		if field.Mask {
			masked = append(masked, field.Index)
		}
	}
	if len(masked) > 0 {
		d.lines = append(d.lines, maskedPositions(masked))
	}
}

// A failed stream can quote an unmasked cell or a bound filter value.
func exportFailure(err error) string {
	switch {
	case errors.Is(err, export.ErrGridColumnsChanged):
		return export.ErrGridColumnsChanged.Error()
	case errors.Is(err, errSQLRerun):
		return errSQLRerun.Error()
	case errors.Is(err, os.ErrExist):
		return "Destination file exists. Choose a new path."
	case errors.Is(err, context.DeadlineExceeded):
		return "Export timed out."
	default:
		return "Check the destination and refresh the result before exporting again."
	}
}

func (d *dialog) reviewReportSuggestions() {
	r := d.report
	if len(r.plan.review.Suggestions) == 0 {
		return
	}
	d.lines = append(d.lines, "Suggested masks · a to select all and review again")
	for _, s := range r.plan.review.Suggestions {
		label := strconv.Quote(r.sample.Data.Columns[s.Index])
		d.lines = append(d.lines, fmt.Sprintf("#%d %s · %s", s.Index+1, label, s.Reason))
	}
}

// Saved reports run again. Put accepted labels into the existing edit field
// so they are visible, editable and required to match on the next read.
func (d *dialog) acceptReportSuggestions() tea.Cmd {
	r := d.report
	r.field = len(r.template.Parameters)
	field := &r.fields[r.field]
	labels := []string{}
	if field.value != "" {
		labels = append(labels, field.value)
	}
	for _, s := range r.plan.review.Suggestions {
		label := strings.TrimSpace(r.sample.Data.Columns[s.Index])
		if strings.Contains(label, ",") || render.Cell(label) != label {
			return d.editReport("Use simple aliases for suggested masks")
		}
		// A single label already covers every case-insensitive duplicate.
		if !slices.ContainsFunc(labels, func(old string) bool { return strings.EqualFold(old, label) }) {
			labels = append(labels, label)
		}
	}
	field.value = strings.Join(labels, ", ")
	return d.prepareReport()
}
