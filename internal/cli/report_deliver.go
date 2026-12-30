package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/export"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/reporttemplate"
	"github.com/spf13/pflag"
)

var deliverCommand = command{"report deliver", "NAME --output-format FORMAT... --zip NEW.zip", "Export a complete saved report on one explicit target to a verified local ZIP. Repeat --output-format for each document"}

func isReportDeliver(f *pflag.FlagSet) bool {
	return f.Arg(0) == "report" && f.Arg(1) == "deliver"
}

// Never consume a missing value's next flag as a title, path or
// selector, silently dropping a mask or changing the target.
func missingDeliveryValue(flag *pflag.Flag) bool {
	values := []string{flag.Value.String()}
	if list, ok := flag.Value.(pflag.SliceValue); ok {
		values = list.GetSlice()
	}
	return slices.ContainsFunc(values, func(value string) bool { return strings.HasPrefix(value, "--") })
}

func (o *options) validateDelivery(f *pflag.FlagSet) error {
	targets := 0
	invalid := false
	f.Visit(func(flag *pflag.Flag) {
		switch flag.Name {
		case "demo", "conn", "dsn", "sqlite":
			targets++
			if strings.TrimSpace(flag.Value.String()) == "" {
				invalid = true
			}
		case "min-rows", "max-rows", "max-drop-percent", "max-rise-percent", "delivery-id":
		case "zip", "review", "output-format", "param", "mask", "require-mask", "mask-suggested", "report-theme", "title",
			"contract", "require-complete", "timeout", "limit", "period", "key", "value", "dry-run", "format", "json", "keep-receipts":
		default:
			invalid = true
		}
		if missingDeliveryValue(flag) {
			invalid = true
		}
	})
	if invalid || f.NArg() != 3 || targets != 1 || f.Changed("demo") && !o.demo ||
		f.Changed("conn") && config.ValidateConnectionName(o.name) != nil ||
		o.timeout <= 0 || o.limit < 1 || f.Changed("require-complete") && !o.requireComplete ||
		f.Changed("format") && o.format != "json" && (o.format != "table" || o.json) {
		return errors.New("use report deliver NAME --output-format FORMAT --zip NEW.zip with exactly one of --demo, --conn, --dsn or --sqlite, see lazydb help report deliver --json")
	}
	o.requireComplete = true
	if err := export.ValidateDeliveryZIP(o.bundle.ZIP); err != nil {
		return err
	}
	if !validReportFormats(o.outputFormats) {
		return errors.New("choose each --output-format once from " + strings.Join(reportFormats, ", "))
	}
	if o.reviewDelivery && slices.ContainsFunc(o.outputFormats, func(f string) bool { return f != "csv" && f != "html" }) {
		return errors.New("choose only csv and html formats for --review")
	}
	if f.Changed("title") && (!utf8.ValidString(o.title) || !slices.Contains(o.outputFormats, "html") && !slices.Contains(o.outputFormats, "pdf")) {
		return errors.New("use a UTF-8 --title with HTML or PDF")
	}
	var err error
	if o.deliveryMasks, err = o.requiredMaskIndexes(); err != nil {
		return err
	}
	if f.Changed("period") || f.Changed("key") || f.Changed("value") {
		if o.compare.period == "" || len(o.keys) == 0 || len(o.compare.values) == 0 || o.limit > export.DisplayMaxRows {
			return fmt.Errorf("previous-period comparison requires --period PARAM, --key COLUMN and --value COLUMN together, with --limit at most %d", export.DisplayMaxRows)
		}
		return validateComparisonColumns(o.keys, o.compare.values)
	}
	return nil
}

// Validate the complete current set first. Change only the named calendar
// parameter, then let the template bind every occurrence in marker order.
func (o options) bindDeliveryPeriods(t *reporttemplate.Template) (*boundReport, error) {
	after, err := t.Args(o.params)
	if err != nil {
		return nil, errors.New("check --param names and types with report describe and supply each required value once")
	}
	for _, p := range t.Parameters {
		if p.Name != o.compare.period || p.Type != "date" && p.Type != "month" {
			continue
		}
		layout, months, days := time.DateOnly, 0, -1
		if p.Type == "month" {
			layout, months, days = "2006-01", -1, 0
		}
		previous := slices.Clone(o.params)
		for i, arg := range o.params {
			name, value, _ := strings.Cut(arg, "=")
			if name != p.Name {
				continue
			}
			current, err := time.Parse(layout, value)
			if err != nil {
				return nil, errors.New("invalid current period")
			}
			previous[i] = name + "=" + current.AddDate(0, months, days).Format(layout)
			before, err := t.Args(previous)
			if err != nil {
				return nil, errors.New("previous period is outside the supported calendar range")
			}
			return &boundReport{Template: t, args: before, afterArgs: after}, nil
		}
	}
	return nil, errors.New("--period must name a month or date parameter, see report describe")
}

func (plan *reportPlan) planDelivery(o options) {
	plan.Destination = "zip"
	if o.quality != (deliveryQuality{}) {
		plan.Verified = append(plan.Verified, "quality_thresholds")
		plan.Deferred = append(plan.Deferred, "quality_rules")
		if o.quality.relative() {
			plan.Deferred = append(plan.Deferred, "compatible_baseline")
		}
	}
	plan.Verified = append(plan.Verified, "zip_path")
	plan.Deferred = append(plan.Deferred, "manifest_verification", "packaged_bytes")
	if o.reviewDelivery {
		plan.Deferred = append(plan.Deferred, "nonempty_mask_coverage", "terminal_review", "confirmed_publication")
	}
	if len(o.deliveryMasks) > 0 {
		plan.Deferred = append(plan.Deferred, "required_mask_positions")
	}
	if o.suggestions.accept {
		plan.Deferred = append(plan.Deferred, "suggested_masks")
	}
	if o.compare.period != "" {
		plan.ReadTiming = export.DeliveryTiming
		plan.Verified = append(plan.Verified, "previous_period_binding")
		plan.Deferred = append(plan.Deferred, "comparison_keys_and_values")
	}
}

func (p printer) deliverReport(ctx context.Context, pool db.Backend, t *boundReport, o options, cfg *config.Config, in io.Reader) int {
	d := export.DeliveryOptions{ZIP: o.bundle.ZIP, Formats: o.outputFormats, RequiredMasks: o.deliveryMasks, Report: o.reportOptions()}
	d.Report.Args = t.args
	if o.quality != (deliveryQuality{}) {
		d.CheckQuality = o.deliveryCheck(ctx, pool, t, cfg)
	}
	if o.reviewDelivery {
		d.Review = func(review export.DeliveryReview) error {
			return confirmDelivery(ctx, in, p.err, o.reviewTarget(pool), t.Name, d.ZIP, review)
		}
	}
	if t.afterArgs != nil {
		d.PreviousArgs, d.Report.Args = t.args, t.afterArgs
		d.Keys, d.Values = o.keys, o.compare.values
	}
	var delivered export.DeliveryReceipt
	err := export.Deliver(ctx, pool, t.SQL(pool.Driver()), d, func(r export.DeliveryReceipt) error {
		delivered = r
		p.audit.Result(r.RowCount, false)
		if p.machine {
			return json.NewEncoder(p.out).Encode(r)
		}
		_, err := fmt.Fprintf(p.out, "Verified local ZIP %s · %d bytes · SHA-256 %s\n%s%s", render.Cell(r.ZIP), r.SizeBytes, r.SHA256, r.SummaryText(), r.ComparisonText())
		return err
	})
	if err != nil {
		return p.exportError(1, err)
	}
	p.saveDelivery(ctx, o, t.Name, delivered)
	return 0
}

func deliveryGuide() any {
	return map[string]any{
		"usage": "report deliver " + deliverCommand.Args, "explicit_target": true, "formats": reportFormats,
		"history":          deliveryHistoryGuide,
		"require_complete": true, "offline_plan": "--dry-run",
		"quality":    deliveryQualityGuide,
		"review":     deliveryReviewRule,
		"comparison": "Add --period PARAM --key COLUMN --value COLUMN with the current date or month in --param. " + export.DeliveryTiming,
		"result":     "Private receipt with ZIP path, size, SHA-256, verified inventory and optional comparison. No files are sent.",
	}
}

func describeDelivery(form *helpForm, add func(...string), schemas *schemaBuilder) {
	add("zip", "output-format", "param", "mask", "require-mask", "mask-suggested", "title", "report-theme",
		"contract", "require-complete", "period", "key", "value", "dry-run", "review", "keep-receipts")
	flags := form.Flags
	flags["zip"].Required, flags["output-format"].Required = true, true
	flags["output-format"].Enum = reportFormats
	flags["require-complete"].Default = "true"
	flags["require-complete"].Description = "Always enabled for delivery. Truncation fails the operation."
	flags["period"].Requires = []string{"key", "value"}
	flags["key"].Requires = []string{"period", "value"}
	flags["value"].Requires = []string{"period", "key"}
	form.Files = []string{"zip"}
	form.Constraints = []string{
		"Use an explicit target, a saved template and a new local ZIP. Repeat --param once per name and --output-format once per format. --format selects the private receipt. No files are sent.",
		"Profile masks always apply. Add --mask or --mask-suggested and optionally require zero-based positions with --require-mask. Use --report-theme for HTML and --title for HTML or PDF.",
		contractRule,
		deliveryReviewRule,
		"One complete export, verified against its manifest as the ZIP is written. --dry-run checks inputs offline without opening a connection, inspecting destinations or writing files.",
		fmt.Sprintf("For a comparison, supply the current month or date via --param and name it with --period. Repeat --key for a unique key and --value for numeric measures. Use distinct, unmasked, exact labels. Each period must fit within %d rows by default, %d maximum, and %d bytes. Exports without a comparison have no default row cap.", defaultLimit, export.DisplayMaxRows, export.DisplayMaxBytes),
		export.DeliveryTiming,
	}
	describeQuality(form, add)
	form.Result = &schema{OneOf: []*schema{schemas.of(export.DeliveryReceipt{}), schemas.of(reportPlan{})}}
	describeRetention(form)
	form.Constraints = append(form.Constraints, deliveryHistoryGuide)
	form.Example = "lazydb --demo report deliver sales --param month=2026-01 --output-format csv --output-format html --zip sales.zip --json"
}
