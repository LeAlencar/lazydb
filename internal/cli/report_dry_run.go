package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/lealencar/lazydb/internal/db"
	"github.com/spf13/pflag"
)

// A malformed invocation can still request a dry run. In particular, pflag
// accepts "--csv --dry-run" as an output file named "--dry-run". Respect a
// positional -- separator and explicit false values on normal live runs.
// Also recognize a JSON request after the first flag error.
func dryRunFlags(f *pflag.FlagSet, args []string) (requested bool, format string) {
	if at := f.ArgsLenAtDash(); at >= 0 {
		args = args[:len(args)-(f.NArg()-at)]
	}
	for i, arg := range args {
		name, value, assigned := strings.Cut(arg, "=")
		switch name {
		case "--dry-run":
			enabled, err := strconv.ParseBool(value)
			requested = requested || enabled || err != nil
		case "--json":
			if enabled, _ := strconv.ParseBool(value); !assigned || enabled {
				format = "json"
			}
		case "--format":
			if !assigned && i+1 < len(args) {
				value = args[i+1]
			}
			if format != "json" {
				format = value
			}
		}
	}
	return requested, format
}

// Keep the plan independent of the receipt and raw inputs. Only fixed labels,
// validated formats and counts may appear in either presentation.
type reportPlan struct {
	DryRun         bool     `json:"dry_run"`
	Source         string   `json:"source"`
	Destination    string   `json:"destination"`
	Formats        []string `json:"formats"`
	Chart          string   `json:"chart,omitempty"`
	Limit          int      `json:"limit"`
	MaskCount      int      `json:"mask_count"`
	ParameterCount int      `json:"parameter_count"`
	ReadTiming     string   `json:"read_timing,omitempty"`
	Verified       []string `json:"verified"`
	Deferred       []string `json:"deferred"`
}

func (p printer) planReport(o options, f *pflag.FlagSet, template *boundReport) int {
	// The file writer normally checks this just before reserving the paths.
	if !utf8.ValidString(o.title) {
		return report(p.err, p.machine, 2, errors.New("invalid UTF-8 in report title"))
	}
	plan := reportPlan{
		DryRun: true, Source: "sql", Destination: "files", Chart: o.chart.Kind,
		Limit: o.limit, MaskCount: o.mask.SelectorCount(),
		Verified: []string{"nonempty_sql_input", "output_options", "row_limit"},
		Deferred: []string{"target_resolution", "database_permissions", "sql_syntax", "read_only_execution", "result_columns"},
	}
	if template != nil {
		plan.ParameterCount = len(template.Parameters)
		plan.Source = "template"
		if f.Changed("conn") {
			plan.Deferred = append(plan.Deferred, "required_profile_masks")
		}
		plan.Verified = append(plan.Verified, "template_markers", "parameter_binding")
	}
	if o.writesFiles() {
		if o.outputDir != "" {
			plan.Destination = "directory"
		}
		for _, format := range reportFormats {
			if f.Changed(format) || slices.Contains(o.outputFormats, format) {
				plan.Formats = append(plan.Formats, format)
			}
		}
		plan.Deferred = append(plan.Deferred, "destination_availability", "write_permissions")
		if o.manifestPath != "" {
			plan.Verified = append(plan.Verified, "manifest_paths")
		}
		if o.requireComplete {
			plan.Deferred = append(plan.Deferred, "completeness")
		}
		if isReportDeliver(f) {
			plan.planDelivery(o)
		}
	} else {
		plan.Destination = "stdout"
		plan.Formats = []string{"chart"}
	}
	if plan.MaskCount > 0 {
		plan.Verified = append(plan.Verified, "mask_syntax")
		plan.Deferred = append(plan.Deferred, "mask_matches")
	}
	if plan.Chart != "" {
		plan.Verified = append(plan.Verified, "chart_options")
		plan.Deferred = append(plan.Deferred, "chart_data")
	}
	if o.reportTheme != nil {
		plan.Verified = append(plan.Verified, "report_theme")
	} else if f.Changed("conn") && slices.Contains(plan.Formats, "html") {
		plan.Deferred = append(plan.Deferred, "client_report_theme")
	}
	if o.contract != nil {
		plan.Verified = append(plan.Verified, "contract_syntax")
		plan.Deferred = append(plan.Deferred, "result_contract")
	}

	var err error
	if p.machine {
		err = json.NewEncoder(p.out).Encode(plan)
	} else {
		err = p.table(plan.table())
		if err == nil && plan.ReadTiming != "" {
			_, err = fmt.Fprintln(p.out, plan.ReadTiming)
		}
	}
	if err != nil {
		return report(p.err, p.machine, 1, errors.New("cannot write report plan to stdout"))
	}
	return 0
}

func (plan reportPlan) table() *db.QueryResult {
	limit := "unlimited"
	if plan.Limit > 0 {
		limit = strconv.Itoa(plan.Limit)
	}
	label := strings.NewReplacer("sql", "SQL", "read_only", "read-only", "_", " ")
	table := &db.QueryResult{Columns: []string{"Dry run", "Offline report plan"}, Rows: [][]string{
		{"Source", label.Replace(plan.Source)}, {"Destination", plan.Destination},
		{"Formats", strings.Join(plan.Formats, ", ")}, {"Row limit", limit},
		{"Mask selectors", strconv.Itoa(plan.MaskCount)}, {"Parameters", strconv.Itoa(plan.ParameterCount)},
	}}
	if plan.Chart != "" {
		table.Rows = append(table.Rows, []string{"Chart", plan.Chart})
	}
	add := func(status string, checks []string) {
		for _, check := range checks {
			table.Rows = append(table.Rows, []string{status, label.Replace(check)})
		}
	}
	add("Verified offline", plan.Verified)
	add("Deferred", plan.Deferred)
	return table
}
