package mcpserver

import (
	"context"
	"crypto/rand"
	"errors"
	"maps"
	"os"
	"slices"
	"sync"

	"github.com/lealencar/lazydb/internal/export"
	"github.com/lealencar/lazydb/internal/reporttemplate"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const errReport = toolError("approved report unavailable or invalid parameters")

type reportService struct {
	registry
	templates map[string]*reporttemplate.Template
	root      *os.Root
	running   sync.Mutex
}

// Only opted-in sessions open templates. Pin their contents so subsequent
// edits cannot change a reviewed query or its parameter contract mid-session.
func (r registry) addReports() (*os.Root, error) {
	p := r.policy
	if p == nil || !(p.tools["list_reports"] || p.tools["describe_report"] || p.tools["run_report"]) {
		return nil, nil
	}
	s := &reportService{registry: r, templates: make(map[string]*reporttemplate.Template)}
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
		if err != nil || !queryStart.MatchString(t.SQL(r.pool.Driver())) {
			return nil, errPolicy
		}
		s.templates[name] = t
	}
	if p.tools["run_report"] {
		s.root, err = p.output.open()
		if err != nil {
			return nil, err
		}
	}
	addReportTool(r, "list_reports", "List approved report names for this connection.", s.list)
	addReportTool(r, "describe_report", "Show required parameters and types without the statement.", s.describe)
	addReportTool(r, "run_report", "Create new masked files in the configured directory. Returns file IDs, row count, query completeness, policy limits and zero-based masked column indexes.", s.run)
	return s.root, nil
}

func addReportTool[In, Out any](r registry, name, description string, run func(context.Context, In) (Out, error)) {
	if !r.policy.tools[name] {
		return
	}
	tool := &mcp.Tool{
		Name: name, Description: description,
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: name != "run_report", DestructiveHint: new(false)},
	}
	mcp.AddTool(r.server, tool, func(ctx context.Context, _ *mcp.CallToolRequest, in In) (*mcp.CallToolResult, Out, error) {
		out, err := run(ctx, in)
		auditResult(ctx, out)
		return nil, out, err
	})
}

type reportList struct {
	Reports []string `json:"reports"`
}

func (s *reportService) list(context.Context, struct{}) (reportList, error) {
	return reportList{Reports: slices.Sorted(maps.Keys(s.templates))}, nil
}

type reportName struct {
	Name string `json:"name" jsonschema:"Exact approved report name without extension."`
}

type reportDescription struct {
	Name       string                     `json:"name"`
	Parameters []reporttemplate.Parameter `json:"parameters"`
}

func (s *reportService) describe(_ context.Context, in reportName) (reportDescription, error) {
	t := s.templates[in.Name]
	if t == nil {
		return reportDescription{}, errReport
	}
	return reportDescription{t.Name, t.Parameters}, nil
}

type runReportArgs struct {
	reportName
	Params []string `json:"params,omitempty" jsonschema:"One NAME=VALUE string per required parameter. Use the types returned by describe_report."`
}

// Each call owns its files until the middleware accepts the encoded receipt.
type reportKey struct{}

func (s *reportService) run(ctx context.Context, in runReportArgs) (export.Summary, error) {
	t := s.templates[in.Name]
	mask, approved := s.policy.masks[in.Name]
	pending, _ := ctx.Value(reportKey{}).(*export.PendingReport)
	if t == nil || !approved || s.root == nil || pending == nil {
		return export.Summary{}, errReport
	}
	args, err := t.Args(in.Params)
	if err != nil {
		return export.Summary{}, errReport
	}
	if !s.running.TryLock() {
		return export.Summary{}, toolError("another report is running")
	}
	defer s.running.Unlock()

	o := s.policy.output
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
	result, err := export.Report(ctx, s.pool, t.SQL(s.pool.Driver()), opts)
	if errors.Is(err, export.ErrByteLimit) {
		return export.Summary{}, errOutputLimit
	}
	if err != nil {
		return export.Summary{}, toolError("report failed, check permissions, output limits and required masks")
	}
	return result, nil
}
