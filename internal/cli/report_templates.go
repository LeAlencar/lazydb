package cli

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/lealencar/lazydb/internal/contract"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/errcode"
	"github.com/lealencar/lazydb/internal/export"
	"github.com/lealencar/lazydb/internal/reporttemplate"
	"github.com/spf13/pflag"
)

// Keep validated values with their definition until we know the driver's
// placeholder syntax. Binding must finish before any profile is opened.
type boundReport struct {
	*reporttemplate.Template
	args      []any
	afterArgs []any // Current period when comparing two independent reads.
}

func (o options) bindReport(name string, preset *reporttemplate.Preset) (*boundReport, error) {
	var t *reporttemplate.Template
	if preset != nil {
		t = preset.Template
	} else {
		var err error
		t, err = reporttemplate.Load(name)
		if err != nil {
			return nil, err
		}
	}
	if o.compare.period != "" {
		if o.bundle.ZIP != "" {
			return o.bindDeliveryPeriods(t)
		}
		return o.compare.bind(t, o.params)
	}
	args, err := t.Args(o.params)
	if err != nil {
		if o.dryRun {
			// Binding diagnostics can include names from the definition.
			return nil, errors.New("check --param names and types with report describe and supply each required value once")
		}
		return nil, err
	}
	return &boundReport{Template: t, args: args}, nil
}

func templateGuide() any {
	return map[string]any{
		"source":                "reports/NAME.sql beside config.json (see config path)",
		"max_bytes":             reporttemplate.MaxBytes,
		"offline":               []string{"report list", "report describe NAME", "report run NAME --dry-run", "report deliver NAME --dry-run", "report package -f LAYOUT.json --zip NEW.zip --dry-run", "report incremental NAME --dry-run"},
		"required_report_masks": "Saved profiles can require column labels per report for preview, compare, run, deliver, package, incremental, dashboard and approved MCP exports. Other masks add to these.",
		"compare":               reportCompareGuide(),
		"presets":               presetGuide(),
		"incremental":           "Use --conn PROFILE report incremental NAME [--lower VALUE] --upper VALUE --csv FILE. Matching lower and upper markers (int, date or month), [lower,upper). Use --dry-run to check local state.",
		"preview": map[string]any{
			"usage":           "--conn PROFILE report preview NAME [--param NAME=VALUE] [--mask COLUMN] [--limit N]",
			"read_only":       true,
			"explicit_target": true,
			"default_limit":   defaultPreviewLimit,
			"max_limit":       maxPreviewLimit,
			"result":          "query_result on stdout, no files. The row limit does not bound database work.",
		},
		"run":    "report run NAME --param NAME=VALUE",
		"marker": "{{name:type}}",
		"types": map[string]string{
			"text": "UTF-8 without NUL", "int": "signed 64-bit integer", "bool": "true or false",
			"date": "YYYY-MM-DD", "month": "YYYY-MM",
		},
		"parameters":     "Supply each name exactly once. Arguments are bound as values in marker order.",
		"outputs":        "Use explicit report paths or --output-dir DIR with one --output-format per file. Both return the report receipt.",
		"output_formats": reportFormats,
	}
}

func reportDiscovery(f *pflag.FlagSet) bool {
	return f.Arg(0) == "report" && (f.Arg(1) == "list" || f.Arg(1) == "presets" || f.Arg(1) == "describe")
}

func executesTemplate(f *pflag.FlagSet) bool {
	return f.Arg(0) == "report" && (f.Arg(1) == "preview" || isReportCompare(f) || isReportDeliver(f) || f.Arg(1) == "run" || f.Arg(1) == "incremental")
}

func (p printer) discoverReports(action, name string) int {
	if action == "list" || action == "presets" {
		key, list := "reports", reporttemplate.List
		if action == "presets" {
			key, list = "presets", reporttemplate.ListPresets
		}
		names, err := list()
		if err == nil {
			err = p.names(key, names)
		}
		if err != nil {
			return report(p.err, p.machine, 1, err)
		}
		return 0
	}
	t, err := reporttemplate.Load(name)
	if err != nil {
		return report(p.err, p.machine, 2, err)
	}
	p.audit.Result(len(t.Parameters), false)
	if p.machine {
		return output(p.out, p.err, t)
	}
	if _, err := fmt.Fprintln(p.out, t.Name); err != nil {
		return report(p.err, false, 1, err)
	}
	r := &db.QueryResult{Columns: []string{"Required parameter", "Type"}}
	for _, param := range t.Parameters {
		r.Rows = append(r.Rows, []string{param.Name, param.Type})
	}
	if err := p.table(r); err != nil {
		return report(p.err, false, 1, err)
	}
	return 0
}

// Query and driver errors may quote the SQL, arguments or returned data.
func templateRunError(ctx context.Context, err error) error {
	if v, ok := errors.AsType[*contract.Violation](err); ok && ctx.Err() == nil {
		return v
	}
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.Is(err, os.ErrExist):
		return errcode.ExportConflict.New("report destination already exists")
	case errors.Is(err, export.ErrIncomplete):
		return export.ErrIncomplete
	default:
		return errcode.Redact(err, "report failed, check the read-only SQL, column masks and output paths")
	}
}
