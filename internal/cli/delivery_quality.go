package cli

import (
	"context"
	"errors"
	"math/bits"
	"slices"
	"strconv"
	"strings"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/export"
	"github.com/lealencar/lazydb/internal/receipts"
	"github.com/spf13/pflag"
)

// An omitted threshold differs from a strict zero. Always read decimal,
// including a value with leading zeros.
type qualityLimit struct{ n *int }

func (v *qualityLimit) Type() string { return "int" }
func (v *qualityLimit) String() string {
	if v.n == nil {
		return ""
	}
	return strconv.Itoa(*v.n)
}
func (v *qualityLimit) Set(s string) error {
	n, err := strconv.ParseUint(s, 10, strconv.IntSize-1)
	if err != nil {
		return errors.New("expected a nonnegative decimal integer")
	}
	v.n = new(int(n))
	return nil
}

type deliveryQuality struct{ minRows, maxRows, drop, rise qualityLimit }

var qualityFlags = []string{"min-rows", "max-rows", "max-drop-percent", "max-rise-percent"}

func (q *deliveryQuality) flags(f *pflag.FlagSet) {
	f.Var(&q.minRows, "min-rows", "Minimum rows required by report deliver (inclusive)")
	f.Var(&q.maxRows, "max-rows", "Maximum rows allowed by report deliver (inclusive)")
	f.Var(&q.drop, "max-drop-percent", "Maximum row count drop for report deliver, whole percent (0–100) with --conn and --delivery-id")
	f.Var(&q.rise, "max-rise-percent", "Maximum row count increase for report deliver, whole percent with --conn and --delivery-id")
}

func (q deliveryQuality) relative() bool { return q.drop.n != nil || q.rise.n != nil }

func (o options) validateQuality(f *pflag.FlagSet, args []string, duplicate string, parseFailed bool) error {
	// A missing value on another flag must never consume a requested rule.
	if at := f.ArgsLenAtDash(); at >= 0 {
		args = args[:len(args)-(f.NArg()-at)]
	}
	for _, arg := range args {
		name, _, _ := strings.Cut(arg, "=")
		if flag, ok := strings.CutPrefix(name, "--"); ok && slices.Contains(qualityFlags, flag) &&
			(!isReportDeliver(f) || !f.Changed(flag) || parseFailed || duplicate != "") {
			return errors.New("use each row quality threshold once with report deliver and a nonnegative whole number")
		}
	}
	q := o.quality
	if q.minRows.n != nil && q.maxRows.n != nil && *q.minRows.n > *q.maxRows.n {
		return errors.New("--min-rows cannot exceed --max-rows")
	}
	if q.drop.n != nil && *q.drop.n > 100 {
		return errors.New("--max-drop-percent cannot exceed 100")
	}
	if isReportDeliver(f) && (q.relative() || f.Changed("delivery-id")) &&
		(!q.relative() || o.name == "" || !config.ValidReportName(o.receipts.deliveryID)) {
		return errors.New("report deliver percentage checks require --conn and --delivery-id ID together, using report naming rules for the ID")
	}
	return nil
}

func (o options) deliveryCheck(ctx context.Context, pool db.Backend, t *boundReport, cfg *config.Config) func(int, export.Metadata) export.QualityViolation {
	return func(rows int, m export.Metadata) export.QualityViolation {
		q := o.quality
		if q.minRows.n != nil && rows < *q.minRows.n {
			return "min_rows"
		}
		if q.maxRows.n != nil && rows > *q.maxRows.n {
			return "max_rows"
		}
		if !q.relative() {
			return ""
		}
		tags := o.receiptProvenance(t, cfg, pool, &m, false)
		prior, found, err := receipts.Previous(ctx, o.name, t.Name, tags)
		switch {
		case err != nil:
			return "history_unavailable"
		case !found:
			return "missing_baseline"
		case prior == 0:
			return "empty_baseline"
		case rows < prior && q.drop.exceeded(prior-rows, prior):
			return "max_drop_percent"
		case rows > prior && q.rise.exceeded(rows-prior, prior):
			return "max_rise_percent"
		}
		return ""
	}
}

// Compare 100 * delta > threshold * prior exactly even for large counts.
func (v qualityLimit) exceeded(delta, prior int) bool {
	if v.n == nil {
		return false
	}
	hi, lo := bits.Mul64(uint64(delta), 100)
	hiLimit, loLimit := bits.Mul64(uint64(prior), uint64(*v.n))
	return hi > hiLimit || hi == hiLimit && lo > loLimit
}

const deliveryQualityGuide = "Inclusive --min-rows and --max-rows check the complete current result. --max-drop-percent and --max-rise-percent require --conn and --delivery-id for the current delivery. Compare with the newest complete matching tagged delivery of a different ID. Missing, incompatible or zero baselines block delivery. Seed with report run --keep-receipts N --delivery-id ID. See error.quality_rule."

func describeQuality(form *helpForm, add func(...string)) {
	add("delivery-id")
	add(qualityFlags...)
	for _, name := range qualityFlags {
		form.Flags[name].Minimum = new(0)
	}
	form.Flags["max-drop-percent"].Maximum = new(100)
	for _, name := range []string{"max-drop-percent", "max-rise-percent"} {
		form.Flags[name].Requires = []string{"conn", "delivery-id"}
	}
	form.Flags["delivery-id"].Requires = []string{"conn"}
	form.Constraints = append(form.Constraints, deliveryQualityGuide)
}

func qualityRuleSchema() *schema {
	return &schema{Type: "string", Enum: []any{"min_rows", "max_rows", "max_drop_percent", "max_rise_percent",
		"missing_baseline", "empty_baseline", "history_unavailable"}}
}
