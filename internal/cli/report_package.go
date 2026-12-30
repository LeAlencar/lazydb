package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/export"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/reporttemplate"
	"github.com/spf13/pflag"
)

var packageCommand = command{"report package", "-f LAYOUT.json --zip NEW.zip", "Package complete saved reports from one target with HTML, CSV and a verified inventory"}

func isReportPackage(f *pflag.FlagSet) bool {
	return f.Arg(0) == "report" && f.Arg(1) == "package"
}

func (o *options) validatePackage(f *pflag.FlagSet) error {
	var targets int
	var invalid bool
	f.Visit(func(flag *pflag.Flag) {
		switch flag.Name {
		case "conn", "dsn", "sqlite", "demo":
			targets++
		case "file", "zip", "param", "report-theme", "timeout", "dry-run", "json", "format":
		default:
			invalid = true
		}
		values := []string{flag.Value.String()}
		if list, ok := flag.Value.(pflag.SliceValue); ok {
			values = list.GetSlice()
		}
		for _, value := range values {
			if strings.TrimSpace(value) == "" || strings.HasPrefix(value, "--") {
				invalid = true
			}
		}
	})
	if invalid || f.NArg() != 2 || targets != 1 || f.Changed("demo") && !o.demo ||
		f.Changed("conn") && config.ValidateConnectionName(o.name) != nil ||
		o.file == "" || o.file == "-" || o.timeout <= 0 ||
		f.Changed("format") && o.format != "json" && (o.format != "table" || o.json) {
		return errors.New("use report package -f LAYOUT.json --zip NEW.zip with exactly one of --conn, --demo, --sqlite or --dsn")
	}
	// The overview always participates in explicit and client theme selection.
	o.outputFormats = []string{"csv", "html"}
	return export.ValidateDeliveryZIP(o.bundle.ZIP)
}

// Decode the extra package fields separately so ordinary dashboards keep
// their original strict layout schema. No section can select a target.
func loadPackageLayout(path string, params []string) (*dashboardLayout, error) {
	var file struct {
		Version  int    `json:"version"`
		Title    string `json:"title"`
		Sections []struct {
			ID string `json:"id"`
			layoutSection
		} `json:"sections"`
	}
	if err := readLayout(path, &file); err != nil {
		return nil, err
	}
	if file.Version != 1 || !validHeading(file.Title) || len(file.Sections) < 1 || len(file.Sections) > maxSections {
		return nil, fmt.Errorf("expected a version 1 package with a title and 1 to %d sections", maxSections)
	}
	layout := &dashboardLayout{Title: file.Title}
	seen := make(map[string]bool)
	for i, s := range file.Sections {
		key := strings.ToLower(s.ID)
		if !reporttemplate.ValidName(s.ID) || seen[key] {
			return nil, fmt.Errorf("section %d needs a unique public id using saved report naming rules", i+1)
		}
		seen[key] = true
		s.id = s.ID
		layout.Sections = append(layout.Sections, s.layoutSection)
	}
	if err := layout.prepare(params); err != nil {
		return nil, err
	}
	return layout, nil
}

type packagePlan struct {
	DryRun         bool                 `json:"dry_run"`
	SharedSnapshot bool                 `json:"shared_snapshot"`
	ReadTiming     string               `json:"read_timing"`
	ParameterCount int                  `json:"parameter_count"`
	Sections       []packagePlanSection `json:"sections"`
	Deferred       []string             `json:"deferred"`
}

type packagePlanSection struct {
	ID        string `json:"id"`
	View      string `json:"view"`
	Limit     int    `json:"limit"`
	MaskCount int    `json:"mask_count"`
}

func (p printer) planPackage(layout *dashboardLayout, o options) int {
	plan := packagePlan{DryRun: true, ReadTiming: export.PackageTiming, ParameterCount: len(o.params),
		Deferred: []string{"target_resolution", "read_only_execution", "mask_matches", "chart_and_metric_data", "completeness", "destination_availability", "packaged_bytes"}}
	if o.name != "" {
		plan.Deferred = append(plan.Deferred, "required_profile_masks")
		if o.reportTheme == nil {
			plan.Deferred = append(plan.Deferred, "client_report_theme")
		}
	}
	for _, s := range layout.Sections {
		view := "table"
		if s.Metric {
			view = "metric"
		} else if s.Chart != nil {
			view = s.Chart.Kind
		}
		plan.Sections = append(plan.Sections, packagePlanSection{s.id, view, s.Limit, s.mask.SelectorCount()})
	}
	if p.machine {
		return output(p.out, p.err, plan)
	}
	var text strings.Builder
	fmt.Fprintf(&text, "Offline package plan · %d parameters\n%s\n", plan.ParameterCount, plan.ReadTiming)
	for _, s := range plan.Sections {
		fmt.Fprintf(&text, "%s · %s · limit %d · %d mask selectors\n", s.ID, s.View, s.Limit, s.MaskCount)
	}
	fmt.Fprintf(&text, "Deferred checks · %s\n", strings.ReplaceAll(strings.Join(plan.Deferred, ", "), "_", " "))
	if _, err := fmt.Fprint(p.out, text.String()); err != nil {
		return report(p.err, false, 1, errors.New("cannot write the package plan"))
	}
	return 0
}

func (p printer) reportPackage(ctx context.Context, pool db.Backend, layout *dashboardLayout, o options) int {
	opts := export.PackageOptions{ZIP: o.bundle.ZIP, Title: layout.Title, Theme: o.reportTheme}
	for _, s := range layout.Sections {
		opts.Sections = append(opts.Sections, export.PackageSection{ID: s.id, Name: s.Name, SQL: s.bound.SQL(pool.Driver()), Args: s.bound.args, Mask: s.mask,
			Limit: s.Limit, Chart: s.Chart, Metric: s.Metric})
	}
	err := export.ReportPackage(ctx, pool, opts, func(r export.PackageReceipt) error {
		var rows int
		for _, s := range r.Sections {
			rows += s.RowCount
		}
		p.audit.Result(rows, false)
		if p.machine {
			return json.NewEncoder(p.out).Encode(r)
		}
		var text strings.Builder
		fmt.Fprintf(&text, "Verified local ZIP %s · %d bytes · SHA-256 %s\n%s\n", render.Cell(r.ZIP), r.SizeBytes, r.SHA256, r.ReadTiming)
		for _, s := range r.Sections {
			fmt.Fprintf(&text, "%s · %s · %s · complete · masked indexes %v\n", s.ID, s.File.Name, db.RowCountLabel(s.RowCount), s.Metadata.MaskedColumns)
		}
		text.WriteString("Review overview.html, the CSV files and inventory.json privately before sharing.\n")
		_, err := fmt.Fprint(p.out, text.String())
		return err
	})
	if err != nil {
		return report(p.err, p.machine, 1, err)
	}
	return 0
}

const packageLayoutRule = "Version 1 JSON layout up to 64 KiB with title and 1–12 ordered sections. Each needs a unique public id, name, saved report and limit from 1 to 500. Optional mask array, metric (one cell, limit 1) or chart (line, bar, auto). No per-section targets."
const packagePlanRule = "Supply each shared typed --param NAME=VALUE once. --dry-run checks the layout and bindings offline. Profile masks apply in addition to layout masks. An explicit --report-theme replaces the client theme."
const packageOutputRule = "Require every section complete. A verified local ZIP contains overview.html, one masked CSV per section and inventory.json. Review privately before sharing. Nothing is sent."

func packageGuide() any {
	return map[string]any{"usage": "report package " + packageCommand.Args, "layout": packageLayoutRule, "planning": packagePlanRule,
		"result": packageOutputRule, "read_timing": export.PackageTiming, "explicit_target": true, "shared_snapshot": false,
		"max_overview_bytes": export.MaxOverviewBytes, "max_sections": maxSections, "max_rows_per_section": export.DisplayMaxRows}
}

func describePackage(form *helpForm, add func(...string), schemas *schemaBuilder) {
	add("file", "zip", "param", "dry-run", "report-theme")
	form.Flags["file"].Required, form.Flags["zip"].Required = true, true
	form.Files = []string{"zip"}
	form.Constraints = []string{packageLayoutRule, packagePlanRule, export.PackageTiming, packageOutputRule,
		"Use a new local ZIP in a directory supporting hard links. Each section allows 256 columns and 4 MiB of masked text. The HTML overview is limited to 32 MiB."}
	form.Result = &schema{OneOf: []*schema{schemas.of(export.PackageReceipt{}), schemas.of(packagePlan{})}}
	form.Example = "lazydb --demo report package -f package.json --param minimum=0 --zip orders.zip --json"
}
