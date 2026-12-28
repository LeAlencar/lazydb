package mcpserver

import (
	"context"
	"crypto/rand"
	"errors"
	"maps"
	"os"
	"slices"
	"sync"

	"github.com/lealencar/lazydb/internal/activity"
	"github.com/lealencar/lazydb/internal/export"
	"github.com/lealencar/lazydb/internal/reporttemplate"
)

const errReport = toolError("approved report unavailable or invalid parameters")

type reportService struct {
	templates map[string]*reporttemplate.Template
	root      *os.Root
	running   sync.Mutex
}

// Only opted-in sessions open templates. Pin their contents so subsequent
// edits cannot change a reviewed query or its parameter contract mid-session.
func (p *Policy) loadReports() (*reportService, error) {
	if p == nil || !(p.tools["list_reports"] || p.tools["describe_report"] || p.tools["run_report"]) {
		return nil, nil
	}
	s := &reportService{templates: make(map[string]*reporttemplate.Template)}
	names, err := reporttemplate.List()
	if err != nil {
		return nil, errPolicy
	}
	for name := range p.reports {
		// Require exact spelling even on case-insensitive filesystems.
		if _, found := slices.BinarySearch(names, name); !found {
			return nil, errPolicy
		}
		t, err := reporttemplate.Load(name)
		// Only bind markers vary by driver. Check the first keyword offline.
		if err != nil || !queryStart.MatchString(t.SQL("")) {
			return nil, errPolicy
		}
		s.templates[name] = t
	}
	if p.tools["run_report"] {
		s.root, err = p.output.open()
		if err != nil {
			return nil, err
		}
		if b := p.grant; b != nil && b.output != nil && !b.output.matches(s.root, s.templates[b.report]) {
			s.close()
			return nil, errGrant
		}
	}
	return s, nil
}

func (s *reportService) close() {
	if s != nil && s.root != nil {
		s.root.Close()
	}
}

type reportList struct {
	Reports []string `json:"reports"`
}

func (t tools) listReports(context.Context, struct{}) (reportList, error) {
	return reportList{Reports: slices.Sorted(maps.Keys(t.reports.templates))}, nil
}

type reportName struct {
	Name string `json:"name" jsonschema:"Exact approved report name without extension."`
}

type reportDescription struct {
	Name       string                     `json:"name"`
	Parameters []reporttemplate.Parameter `json:"parameters"`
}

func (t tools) describeReport(_ context.Context, in reportName) (reportDescription, error) {
	template := t.reports.templates[in.Name]
	if template == nil {
		return reportDescription{}, errReport
	}
	return reportDescription{template.Name, template.Parameters}, nil
}

type runReportArgs struct {
	reportName
	Params []string `json:"params,omitempty" jsonschema:"One NAME=VALUE string per required parameter. Use the types returned by describe_report."`
}

// Each call owns its files until the middleware accepts the encoded receipt.
type reportKey struct{}

func (t tools) runReport(ctx context.Context, in runReportArgs) (export.Summary, error) {
	template := t.reports.templates[in.Name]
	s := t.reports
	mask, approved := t.policy.masks[in.Name]
	pending, _ := ctx.Value(reportKey{}).(*export.PendingReport)
	if template == nil || !approved || s.root == nil || pending == nil {
		return export.Summary{}, errReport
	}
	args, err := template.Args(in.Params)
	if err != nil {
		return export.Summary{}, errReport
	}
	if !s.running.TryLock() {
		return export.Summary{}, toolError("another report is running")
	}
	defer s.running.Unlock()

	o := t.policy.output
	opts := export.Options{Root: s.root, Mask: mask, Limit: o.MaxRows, MaxBytes: o.MaxBytes, Args: args, Pending: pending}
	id := rand.Text()
	for _, format := range o.Formats {
		switch format {
		case "csv":
			opts.CSV = id + ".csv"
		case "html":
			opts.HTML = id + ".html"
		case "xlsx":
			opts.XLSX = id + ".xlsx"
		}
	}
	result, err := export.Report(ctx, t.pool, template.SQL(t.pool.Driver()), opts)
	if errors.Is(err, export.ErrByteLimit) {
		return export.Summary{}, errOutputLimit
	}
	if err != nil {
		return export.Summary{}, toolError("report failed, check permissions, output limits and required masks").causedBy(err)
	}
	if result.Metadata != nil {
		activity.StageReceipt(ctx, activity.Receipt{
			Rows: result.RowCount, Files: len(result.Files), Masked: len(result.Metadata.MaskedColumns), Truncated: result.Truncated,
		})
	}
	return result, nil
}
