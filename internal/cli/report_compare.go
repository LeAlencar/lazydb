package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/errcode"
	"github.com/lealencar/lazydb/internal/export"
	"github.com/lealencar/lazydb/internal/reporttemplate"
	"github.com/lealencar/lazydb/internal/rowdata"
	"github.com/spf13/pflag"
)

const (
	reportCompareArgs   = "NAME --conn PROFILE --period PARAM --before VALUE --after VALUE --key COLUMN --value COLUMN"
	reportCompareTiming = "Independent reads use --before first and --after second. Data can change between reads."
)

type reportCompareOptions struct {
	period, before, after string
	values                []string
}

func (c *reportCompareOptions) flags(f *pflag.FlagSet) {
	f.StringVar(&c.period, "period", "", "Name of the month or date parameter for report compare or report deliver")
	f.StringVar(&c.before, "before", "", "Baseline period for report compare")
	f.StringVar(&c.after, "after", "", "Second period for report compare")
	f.StringArrayVar(&c.values, "value", nil, "Exact numeric column for report compare or report deliver (repeatable)")
}

func reportCompareFlags(f *pflag.FlagSet) bool {
	return f.Changed("period") || f.Changed("before") || f.Changed("after") || f.Changed("value")
}

func isReportCompare(f *pflag.FlagSet) bool {
	return f.Arg(0) == "report" && f.Arg(1) == "compare"
}

func (o options) validateReportCompare(f *pflag.FlagSet) error {
	var extra bool
	f.Visit(func(flag *pflag.Flag) {
		switch flag.Name {
		case "conn", "period", "before", "after", "param", "key", "value", "mask", "limit", "timeout", "format", "json":
		default:
			extra = true
		}
	})
	c := o.compare
	if extra || f.NArg() != 3 || config.ValidateConnectionName(o.name) != nil ||
		c.period == "" || c.before == "" || c.after == "" || len(o.keys) == 0 || len(c.values) == 0 ||
		f.Changed("format") && o.format != "json" && (o.format != "table" || o.json) {
		return errors.New("usage: lazydb report compare " + reportCompareArgs + " [--param NAME=VALUE] [--mask COLUMN]")
	}
	if c.before == c.after {
		return errors.New("supply distinct --before and --after periods")
	}
	if o.timeout <= 0 || o.limit < 1 || o.limit > export.DisplayMaxRows {
		return fmt.Errorf("report compare requires a positive --timeout and --limit between 1 and %d", export.DisplayMaxRows)
	}
	return validateComparisonColumns(o.keys, c.values)
}

func validateComparisonColumns(keys, values []string) error {
	columns := slices.Concat(keys, values)
	for i, name := range columns {
		if i >= export.DisplayMaxColumns || !utf8.ValidString(name) || strings.TrimSpace(name) == "" ||
			len(name) > export.DisplayMaxLabelBytes || slices.Contains(columns[:i], name) {
			return errors.New("supply distinct, nonempty --key and --value columns within the column and label limits")
		}
	}
	return nil
}

// Load the definition only once. Validate both sets of arguments before
// resolving the saved profile, including repeated markers and shared values.
func (c reportCompareOptions) bind(t *reporttemplate.Template, shared []string) (*boundReport, error) {
	if !slices.ContainsFunc(t.Parameters, func(p reporttemplate.Parameter) bool {
		return p.Name == c.period && (p.Type == "month" || p.Type == "date")
	}) {
		return nil, errors.New("--period must name a month or date parameter, see report describe")
	}
	shared = slices.Clip(shared)
	before, err := t.Args(append(shared, c.period+"="+c.before))
	if err != nil {
		return nil, fmt.Errorf("--before: %w", err)
	}
	after, err := t.Args(append(shared, c.period+"="+c.after))
	if err != nil {
		return nil, fmt.Errorf("--after: %w", err)
	}
	return &boundReport{Template: t, args: before, afterArgs: after}, nil
}

type reportCompareResult struct {
	Report               string   `json:"report"`
	Connection           string   `json:"connection"`
	Production           bool     `json:"production"`
	Driver               string   `json:"driver"`
	Period               string   `json:"period"`
	Key                  []string `json:"key"`
	Limit                int      `json:"limit"`
	MaxBytes             int      `json:"max_bytes"`
	MaskedColumns        []int    `json:"masked_columns"`
	ProfileMaskedColumns []int    `json:"profile_masked_columns"`
	ReadTiming           string   `json:"read_timing"`
	rowdata.PeriodComparison
}

func (p printer) compareReport(ctx context.Context, pool db.Backend, t *boundReport, o options, profile *config.Connection) int {
	fail := func(code int, err error) int {
		if ctx.Err() != nil {
			return report(p.err, p.machine, 1, ctx.Err())
		}
		return report(p.err, p.machine, code, err)
	}
	sql := t.SQL(pool.Driver())
	var inputs [2]*db.QueryResult
	for i, args := range [][]any{t.args, t.afterArgs} {
		// Bound the original bytes, including columns that will be dropped.
		data, err := export.ReadBounded(ctx, pool, sql, o.limit, export.Mask{}, args...)
		if err != nil {
			side := []string{"before", "after"}[i]
			return fail(1, errcode.Redact(err, side+": cannot read report, check read-only SQL, permissions and size limits"))
		}
		inputs[i] = data
	}
	// ComparePeriods requires identical labels in both reads and excludes
	// all masked fields from the projection, including their NULL bitmaps.
	hidden, err := o.mask.Match(inputs[0].Columns)
	if err != nil {
		return fail(2, err)
	}
	required, err := (export.Mask{}).WithRequired(profile.RequiredReportMasks(t.Name)).Match(inputs[0].Columns)
	if err != nil {
		return fail(2, err)
	}
	summary, err := rowdata.ComparePeriods(ctx, inputs[0], inputs[1], o.keys, o.compare.values, hidden)
	if err != nil {
		return fail(2, err)
	}
	result := reportCompareResult{
		Report: t.Name, Connection: profile.Name, Production: profile.Production, Driver: pool.Driver(),
		Period: o.compare.period, Key: o.keys, Limit: o.limit, MaxBytes: export.DisplayMaxBytes,
		MaskedColumns: []int{}, ProfileMaskedColumns: []int{}, ReadTiming: reportCompareTiming,
		PeriodComparison: *summary,
	}
	for i, masked := range hidden {
		if masked {
			result.MaskedColumns = append(result.MaskedColumns, i)
		}
		if required[i] {
			result.ProfileMaskedColumns = append(result.ProfileMaskedColumns, i)
		}
	}
	if ctx.Err() != nil {
		return fail(1, ctx.Err())
	}
	p.audit.Result(result.ChangedCount+result.AddedCount+result.RemovedCount+result.UnmatchedBeforeCount+result.UnmatchedAfterCount, result.Truncated)
	if p.machine {
		err = json.NewEncoder(p.out).Encode(result)
	} else {
		err = p.printReportComparison(result)
	}
	if err != nil {
		return fail(1, errcode.Redact(err, "cannot write report comparison"))
	}
	return 0
}

func (p printer) printReportComparison(r reportCompareResult) error {
	var summary strings.Builder
	fmt.Fprintf(&summary, "Report %q · %q · %s · production=%t · period %q · key %q\n",
		r.Report, r.Connection, r.Driver, r.Production, r.Period, r.Key)
	fmt.Fprintln(&summary, r.ReadTiming)
	fmt.Fprintf(&summary, "Before %s · after %s · limit %d per period\n", db.RowCountLabel(r.BeforeRowCount), db.RowCountLabel(r.AfterRowCount), r.Limit)
	if r.Truncated {
		fmt.Fprintf(&summary, "Partial counts · before truncated=%t · after truncated=%t\n", r.BeforeTruncated, r.AfterTruncated)
		fmt.Fprintf(&summary, "%d unmatched before · %d unmatched after\n", r.UnmatchedBeforeCount, r.UnmatchedAfterCount)
	}
	fmt.Fprintf(&summary, "%d added · %d removed · %d changed · %d unchanged\n", r.AddedCount, r.RemovedCount, r.ChangedCount, r.UnchangedCount)
	fmt.Fprintf(&summary, "Masked columns (zero-based) %v · required by profile %v\n", r.MaskedColumns, r.ProfileMaskedColumns)
	if _, err := fmt.Fprint(p.out, summary.String()); err != nil {
		return err
	}
	table := &db.QueryResult{
		Columns: []string{"Value", "Before", "After", "Change", "Abs change", "Change %", "NULLs B/A", "Undefined"},
		Numeric: []bool{false, true, true, true, true, true, true, false},
	}
	display := func(s *string) string {
		if s == nil {
			return "—"
		}
		return *s
	}
	for _, t := range r.Totals {
		reason := strings.ReplaceAll(t.UndefinedReason, "_", " ")
		if reason == "" {
			reason = "—"
		}
		table.Rows = append(table.Rows, []string{t.Column, display(t.Before), display(t.After), display(t.Difference),
			display(t.AbsoluteDifference), display(t.PercentageChange), fmt.Sprintf("%d/%d", t.BeforeNulls, t.AfterNulls), reason})
	}
	return p.table(table)
}

func reportCompareGuide() any {
	return map[string]any{
		"usage":     "report compare " + reportCompareArgs + " [--param NAME=VALUE] [--mask COLUMN] [--limit N]",
		"read_only": true, "explicit_profile": true, "read_timing": reportCompareTiming,
		"default_limit": defaultLimit, "max_rows": export.DisplayMaxRows, "max_bytes": export.DisplayMaxBytes,
		"max_columns": export.DisplayMaxColumns, "max_label_bytes": export.DisplayMaxLabelBytes,
		"period": "Use two distinct values of one month or date parameter. Supply the other parameters once.",
		"mask":   "Profile masks and --mask exclude columns before comparison. Masked keys and values are rejected.",
		"result": "Counts and exact totals only. Check truncated and unmatched counts. Unknown totals and undefined percentages are null.",
	}
}
