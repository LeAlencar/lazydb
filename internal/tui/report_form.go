package tui

import (
	"fmt"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/lealencar/lazydb/internal/export"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/tui/components/grid"
)

type reportField struct {
	label, placeholder, value string
	emptyText                 bool
}

func (r *reportFlow) initFields() {
	for _, p := range r.template.Parameters {
		hint := "required"
		switch p.Type {
		case "text":
			hint = "required · ^T empty text"
		case "bool":
			hint = "true or false"
		case "date":
			hint = "YYYY-MM-DD"
		case "month":
			hint = "YYYY-MM"
		}
		r.fields = append(r.fields, reportField{label: p.Name + " (" + p.Type + ")", placeholder: hint})
	}
	r.fields = append(r.fields,
		reportField{label: "Masks", placeholder: "column, column or blank"},
		reportField{label: "CSV", placeholder: "new file or blank"},
		reportField{label: "Offline HTML", placeholder: "new file or blank"})
}

func (d *dialog) editReport(problem string) tea.Cmd {
	r := d.report
	r.stage, r.problem = editingReport, problem
	r.chart = nil
	r.plan, r.sample, d.lines = nil, grid.Model{}, nil
	f := r.fields[r.field]
	d.input = newInput(f.placeholder)
	// Accept terminal paste events only. An asynchronous clipboard reply
	// could arrive after focus returns to the SQL editor.
	d.input.KeyMap.Paste.SetEnabled(false)
	d.input.SetValue(f.value)
	d.input.CursorEnd()
	if f.emptyText {
		d.input.Placeholder = "empty text"
	}
	return d.input.Focus()
}

// A blank user field leaves all required labels in effect. The review,
// sample, export and receipt share the same selection.
func resolveReportMask(raw string, required []string) (export.Mask, string, error) {
	var mask export.Mask
	var labels []string
	if len(required) > 0 {
		labels = append(labels, "required: "+render.Cell(strings.Join(required, ", ")))
	}
	if raw != "" {
		var err error
		mask, err = export.ParseMask([]string{raw})
		if err != nil {
			return export.Mask{}, "", err
		}
		labels = append(labels, render.Cell(raw))
	}
	if len(labels) == 0 {
		return mask, "none", nil
	}
	return mask.WithRequired(required), strings.Join(labels, " + "), nil
}

func (d *dialog) prepareReport() tea.Cmd {
	r := d.report
	params := make([]string, 0, len(r.template.Parameters))
	for i, p := range r.template.Parameters {
		f := r.fields[i]
		if f.value == "" && !f.emptyText {
			r.field = i
			return d.editReport("Missing " + f.label)
		}
		params = append(params, p.Name+"="+f.value)
	}
	args, err := r.template.Args(params)
	if err != nil {
		// Args only identifies the parameter and its declared type.
		return d.editReport(strings.ReplaceAll(err.Error(), "--param ", ""))
	}
	i := len(params)
	mask, masks, err := resolveReportMask(r.fields[i].value, r.required)
	if err != nil {
		r.field = i
		return d.editReport("Use comma-separated labels")
	}
	csv, html := r.fields[i+1].value, r.fields[i+2].value
	if csv != "" && csv == html {
		r.field = i + 2
		return d.editReport("Choose distinct paths")
	}
	r.sample = grid.Model{}
	r.plan = &reportPlan{
		sql:     r.template.SQL(r.target.pool.Driver()),
		options: export.Options{Args: args, Mask: mask, CSV: csv, HTML: html, Title: r.name},
		masks:   masks,
	}
	d.reviewReport(reviewingPreview)
	return nil
}

func (d *dialog) reviewReport(stage reportStage) {
	r := d.report
	r.stage, d.offset = stage, 0
	opts := r.plan.options
	d.lines = []string{"Target  " + r.target.label, "Report  " + r.name, "Masks   " + r.plan.masks}
	if stage == reviewingPreview {
		d.title = "Preview report?"
		d.lines = append(d.lines, fmt.Sprintf("Read up to %d rows · no files", reportSampleLimit))
	} else {
		d.title = "Export all rows?"
		d.lines = append(d.lines, "Sample  "+r.sample.Data.Summary(), "Run again for ALL matching rows. Data may change.")
		d.reviewReportSuggestions()
	}
	if opts.CSV != "" {
		d.lines = append(d.lines, "New CSV   "+strconv.Quote(opts.CSV))
	}
	if opts.HTML != "" {
		d.lines = append(d.lines, "New offline HTML   "+strconv.Quote(opts.HTML))
	}
	for i := range r.template.Parameters {
		f := r.fields[i]
		d.lines = append(d.lines, f.label+"  "+strconv.Quote(f.value))
	}
	if r.target.production {
		d.lines = append(d.lines, "", "Read-only SQL · bound values")
		for _, line := range strings.Split(r.plan.sql, "\n") {
			d.lines = append(d.lines, render.Cell(line))
		}
	}
}

func (m *Model) reportInput(msg tea.Msg, key string) (tea.Cmd, bool) {
	d := m.dialog
	r := d.report
	if !r.matches(m) {
		m.invalidateReport()
		return nil, true
	}
	if d.cancel != nil {
		if key == "esc" || key == "ctrl+x" {
			d.cancel()
			if r.stage == writingReport {
				d.title = "Cancelling export…"
			} else {
				m.running &^= reportWork
				m.dialog = nil
			}
		}
		return nil, true
	}
	if r.chart != nil && key == "esc" {
		r.chart = nil
		return nil, true
	}
	if key == "esc" {
		m.dialog = nil
		return nil, true
	}
	if m.width < 32 || m.height < 12 {
		return nil, true
	}
	if r.stage == editingReport {
		return m.reportFieldInput(msg, key), true
	}
	if key == "tab" {
		return d.editReport(""), true
	}
	if r.stage == reportSample {
		if r.chart != nil {
			r.chartInput(key, m.width-4, m.height-9)
			return nil, true
		}
		switch key {
		case "c":
			r.chart = r.sampleChart("bar", 0)
		case "i":
			m.cell = r.sample.InspectCell()
		case "e":
			if r.plan.options.CSV == "" && r.plan.options.HTML == "" {
				r.field = len(r.template.Parameters) + 1
				return d.editReport("Add a file, preview again"), true
			}
			d.reviewReport(reviewingExport)
		case "up", "down", "left", "right", "h", "j", "k", "l", "home", "end", "pgup", "pgdown", "enter":
			return r.sample.Key(key, m.width-4, m.height-9), true
		}
		return nil, true
	}
	if key == "a" && r.stage == reviewingExport && len(r.plan.review.Suggestions) > 0 {
		return d.acceptReportSuggestions(), true
	}
	if key == "ctrl+y" {
		switch r.stage {
		case reviewingPreview:
			return m.startReport(readingReport), true
		case reviewingExport:
			return m.startReport(writingReport), true
		}
	}
	// Approval pages use the standard scrollable dialog.
	return nil, false
}

func (m *Model) reportFieldInput(msg tea.Msg, key string) tea.Cmd {
	d := m.dialog
	r := d.report
	f := &r.fields[r.field]
	switch key {
	case "ctrl+p":
		return d.prepareReport()
	case "enter", "tab", "down":
		if key == "enter" && r.field == len(r.fields)-1 {
			return d.prepareReport()
		}
		r.field = (r.field + 1) % len(r.fields)
		return d.editReport("")
	case "shift+tab", "up":
		r.field = (r.field + len(r.fields) - 1) % len(r.fields)
		return d.editReport("")
	case "ctrl+t":
		if r.field < len(r.template.Parameters) && r.template.Parameters[r.field].Type == "text" {
			f.value, f.emptyText = "", true
			return d.editReport("")
		}
		return nil
	}
	if paste, ok := msg.(tea.PasteMsg); ok && render.Cell(paste.Content) != paste.Content {
		r.problem = "Paste one line per field"
		return nil
	}
	if _, ok := msg.(tea.MouseMsg); ok {
		return nil
	}
	d.input.SetWidth(m.width - 7)
	var cmd tea.Cmd
	d.input, cmd = d.input.Update(msg)
	if value := d.input.Value(); value != f.value {
		r.problem, f.value, f.emptyText = "", value, false
		d.input.Placeholder = f.placeholder
	}
	return cmd
}
