package tui

import (
	"context"
	"errors"
	"os"
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/export"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/reporttemplate"
	"github.com/lealencar/lazydb/internal/tui/components/grid"
)

const reportSampleLimit = 5

func (m *Model) openReports() tea.Cmd {
	if m.pool == nil {
		m.notify("Saved reports", "Connect to a database first.")
		return nil
	}
	ctx, cancel := context.WithCancel(m.session)
	p := &switcher{title: "Saved reports", source: []paletteEntry{}, loading: true, cancel: cancel}
	m.picker = p
	m.beginWork(searchWork)
	return request(ctx, 5*time.Second, func(context.Context) tea.Msg {
		names, err := reporttemplate.List()
		msg := pickerResult{target: p, failed: err != nil}
		switch {
		case err != nil:
			msg.note = "Cannot list saved reports"
		case len(names) == 0:
			msg.note = "No reports in reports/ beside config.json"
		default:
			for _, name := range names {
				msg.entries = append(msg.entries, paletteEntry{title: name, value: name, action: "report"})
			}
		}
		return msg
	})
}

// A reconnect can have the same display label. Check the live backend,
// profile, route and production guard as well as the displayed target.
type reportTarget struct {
	pool                  db.Backend
	profile, route, label string
	production            bool
}

func (w *workspace) reportTarget() reportTarget {
	label := w.statusbar.Connection()
	if w.clientName != "" {
		label = w.clientLabel() + " · " + label
	} else if w.profileName != "" {
		label = render.Cell(w.profileName) + " · " + label
	}
	return reportTarget{pool: w.pool, profile: w.profileName, route: w.targetKey(), label: label, production: w.production}
}

type reportStage int

const (
	loadingReport reportStage = iota
	editingReport
	reviewingPreview
	readingReport
	reportSample
	reviewingExport
	writingReport
)

type reportFlow struct {
	stage    reportStage
	target   reportTarget
	name     string
	required []string
	template *reporttemplate.Template
	fields   []reportField
	field    int
	problem  string
	plan     *reportPlan
	sample   grid.Model
	chart    *reportChart
	job      context.Context
}

// The worker gets the exact reviewed statement, bindings, mask and files.
// Editing any field discards both the sample and this plan.
type reportPlan struct {
	sql     string
	options export.Options
	masks   string
	review  export.MaskReview
}

type reportResult struct {
	job            context.Context
	template       *reporttemplate.Template
	sample         grid.Model
	summary        export.Summary
	failure        string
	historyWarning string
	changed        bool
	cancelled      bool
}

// A profile can share its database with a less restricted profile. Never
// select rules by DSN, active index or the tab that happens to be visible.
func reportRules(cfg *config.Config, profile, name string) ([]string, bool) {
	if profile == "" {
		return nil, true
	}
	i, err := cfg.Find(profile)
	if err != nil {
		return nil, false
	}
	return cfg.Connections[i].RequiredReportMasks(name), true
}

func (r *reportFlow) matches(m *Model) bool {
	required, ok := reportRules(m.cfg, r.target.profile, r.name)
	return ok && slices.Equal(required, r.required) && r.target == m.reportTarget()
}

// Check the saved rules again in the worker before each read. A change
// outside the TUI must invalidate the review even if the tab is unchanged.
func savedRulesMatch(profile, name string, required []string) bool {
	if profile == "" {
		return true
	}
	cfg, err := config.Load()
	if err != nil {
		return false
	}
	current, ok := reportRules(cfg, profile, name)
	return ok && slices.Equal(required, current)
}

func (m *Model) openReport(name string) tea.Cmd {
	if m.pool == nil {
		m.notify("Saved reports", "Connect to a database first.")
		return nil
	}
	required, ok := reportRules(m.cfg, m.profileName, name)
	if !ok {
		m.notify("Report unavailable", "Check the saved profile and reconnect.")
		return nil
	}
	m.dialog = &dialog{mode: reportDialog, report: &reportFlow{name: name, target: m.reportTarget(), required: required}}
	return m.startReport(loadingReport)
}

func (m *Model) invalidateReport() {
	if d := m.dialog; d != nil && d.report != nil {
		if d.cancel != nil {
			d.cancel()
			m.running &^= reportWork
		}
		m.notify("Report cancelled", "Target changed. Select the report again.")
	}
}

func (m *Model) startReport(stage reportStage) tea.Cmd {
	d := m.dialog
	r := d.report
	timeout := 30 * time.Second
	switch stage {
	case loadingReport:
		d.title = "Loading report…"
	case readingReport:
		d.title = "Reading sample…"
	case writingReport:
		d.title = "Exporting all rows…"
		timeout = 2 * time.Minute
	}
	r.stage, d.offset = stage, 0
	d.lines = []string{r.name, r.target.label}
	m.beginWork(reportWork)
	owner, writer := m.session, &m.reportWrite
	ctx, cancel := context.WithTimeout(owner, timeout)
	r.job, d.cancel = ctx, cancel
	name, pool, template, plan := r.name, r.target.pool, r.template, r.plan
	profile, required := r.target.profile, r.required
	var history deliveryHistory
	if stage == writingReport {
		history = m.deliveryHistory()
	}
	return func() tea.Msg {
		defer cancel()
		result := reportResult{job: ctx}
		// Deliver cancellation to the owning tab after cleanup. A request to
		// cancel can also arrive just after a successful export committed.
		if stage == writingReport {
			writer.Lock()
			defer writer.Unlock()
		}
		if ctx.Err() == nil {
			current, err := reporttemplate.Load(name)
			switch {
			case !savedRulesMatch(profile, name, required):
				result.changed = true
				result.failure = "Profile masks changed or unavailable. Check the configuration and restart lazydb."
			case stage == loadingReport:
				if err != nil {
					result.failure = "Cannot load saved report. Check the file and typed markers."
				} else {
					result.template = current
				}
			case err != nil || !template.SameDefinition(current):
				result.changed = true
				result.failure = "Report changed or unavailable. Select it again."
			case stage == readingReport:
				data, err := export.ReadBounded(ctx, pool, plan.sql, reportSampleLimit, plan.options.Mask, plan.options.Args...)
				if err != nil {
					result.failure = "Preview failed. Check masks, read-only SQL and display limits."
				} else {
					result.sample = grid.New(data)
				}
			case stage == writingReport:
				result.summary, err = export.Report(ctx, pool, plan.sql, plan.options)
				if errors.Is(err, os.ErrExist) {
					result.failure = "File already exists. Choose new paths and preview again."
				} else if err != nil {
					result.failure = "Export failed. Check paths, masks and read-only SQL."
				} else {
					result.historyWarning = history.report(ctx, name, plan.options, result.summary)
				}
			}
		}
		// Driver errors may contain SQL, parameters and returned data.
		if ctx.Err() != nil && len(result.summary.Files) == 0 {
			result.failure = "Report timed out."
			if errors.Is(ctx.Err(), context.Canceled) {
				result = reportResult{job: ctx, cancelled: true}
			}
		}
		return response{owner, result}
	}
}

func (m *Model) finishReport(result reportResult) tea.Cmd {
	d := m.dialog
	if d == nil || d.report == nil || d.report.job != result.job {
		return nil
	}
	r := d.report
	if !r.matches(m) {
		m.invalidateReport()
		return nil
	}
	d.cancel()
	r.job, d.cancel = nil, nil
	if result.cancelled {
		// A cancelled writer has now removed its partial files. Do not
		// mark the tab unread when cancellation finishes in the background.
		m.running &^= reportWork
		m.dialog = nil
		return nil
	}
	m.finishWork(reportWork, result.failure != "")
	switch {
	case result.failure != "":
		if r.template == nil || result.changed {
			m.notify("Report unavailable", result.failure)
			return nil
		}
		return d.editReport(result.failure)
	case result.template != nil:
		r.template = result.template
		r.initFields()
		return d.editReport("")
	case result.sample.Data != nil:
		review, err := r.plan.options.Mask.Review(result.sample.Data.Columns)
		if err != nil {
			return d.editReport("Check the mask labels")
		}
		r.plan.review = review
		r.stage, r.sample = reportSample, result.sample
	case len(result.summary.Files) > 0:
		lines := []string{r.name, r.target.label, "Masks  " + r.plan.masks, db.RowCountLabel(result.summary.RowCount) + " · all matching rows"}
		if meta := result.summary.Metadata; meta != nil && len(meta.MaskedColumns) > 0 {
			lines = append(lines, maskedPositions(meta.MaskedColumns))
		}
		for _, path := range result.summary.Files {
			lines = append(lines, render.Cell(path))
		}
		if result.historyWarning != "" {
			lines = append(lines, result.historyWarning)
		}
		m.dialog = &dialog{title: "Report exported", lines: lines}
	}
	return nil
}
