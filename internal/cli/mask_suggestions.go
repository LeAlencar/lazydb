package cli

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/export"
	"github.com/spf13/pflag"
)

type suggestionOptions struct {
	review, accept bool
}

func (o *suggestionOptions) flags(f *pflag.FlagSet) {
	f.BoolVar(&o.review, "suggest-masks", false, "Review column indexes and reasons on render or a live report without printing rows or writing files")
	f.BoolVar(&o.accept, "mask-suggested", false, "Mask all suggested columns on render or a live report, in addition to required masks and --mask")
}

// A missing value can consume the following flag. In particular, never
// interpret --csv --suggest-masks as permission to write an unmasked file.
func (o suggestionOptions) validate(f *pflag.FlagSet, args []string, duplicate string, parseFailed bool) error {
	if at := f.ArgsLenAtDash(); at >= 0 {
		args = args[:len(args)-(f.NArg()-at)]
	}
	for _, arg := range args {
		name, _, _ := strings.Cut(arg, "=")
		if name != "--suggest-masks" && name != "--mask-suggested" {
			continue
		}
		if parseFailed || duplicate != "" || name == "--suggest-masks" && !o.review || name == "--mask-suggested" && !o.accept {
			return errors.New("invalid mask suggestion flags, use --suggest-masks or --mask-suggested once")
		}
	}
	if !o.review && !o.accept {
		return nil
	}
	supported := f.Arg(0) == "render" || f.Arg(0) == "report" && !reportDiscovery(f)
	if !supported || f.Changed("dry-run") && !((isIncremental(f) || isReportDeliver(f)) && o.accept) {
		return errors.New("mask suggestions require render, report, report preview or report run without --dry-run")
	}
	if o.review && (o.accept || slices.ContainsFunc(reportFormats, f.Changed) ||
		slices.ContainsFunc([]string{"output-dir", "output-format", "title", "report-theme", "chart", "interactive", "limit"}, f.Changed)) {
		return errors.New("use --suggest-masks without --mask-suggested, files, charts, --interactive or --limit")
	}
	return nil
}

func (p printer) reportMaskReview(ctx context.Context, pool db.Backend, sql string, mask export.Mask, args ...any) int {
	columns, err := db.ReadColumns(ctx, pool, sql, args...)
	if ctx.Err() != nil {
		return report(p.err, p.machine, 1, ctx.Err())
	}
	if err != nil || len(columns) == 0 {
		// Driver diagnostics can include SQL, bound parameters or cell text.
		return report(p.err, p.machine, 1, errors.New("mask review failed, check the read-only SQL and result columns"))
	}
	return p.maskReview(columns, mask)
}

func (p printer) maskReview(columns []string, mask export.Mask) int {
	review, err := mask.Review(columns)
	if err != nil {
		return report(p.err, p.machine, 1, err)
	}
	p.audit.Result(len(review.Suggestions), false)
	if p.machine {
		return output(p.out, p.err, review)
	}
	table := &db.QueryResult{Columns: []string{"Index (from 0)", "Mask", "Reason"}}
	for _, i := range review.MaskedColumns {
		table.Rows = append(table.Rows, []string{strconv.Itoa(i), "Already selected", ""})
	}
	for _, s := range review.Suggestions {
		table.Rows = append(table.Rows, []string{strconv.Itoa(s.Index), "Suggested", s.Reason})
	}
	if err = p.table(table); err == nil {
		_, err = fmt.Fprintf(p.out, "\n%d suggested · use --mask LABEL to choose or --mask-suggested to accept all\n", len(review.Suggestions))
	}
	if err != nil {
		return report(p.err, false, 1, errors.New("cannot write mask review"))
	}
	return 0
}

const maskSuggestionRule = "Use --suggest-masks to review zero-based indexes and reasons without rows, files, charts, --interactive, --limit or --mask-suggested. Use --mask-suggested to add all current matches or --mask for selected labels. Neither suggestion flag supports --dry-run."

func maskSuggestionGuide() any {
	return map[string]any{
		"commands":   []string{"render", "report", "report preview", "report run"},
		"usage":      maskSuggestionRule,
		"result":     "masked_columns lists existing masks. suggestions contains additional index and reason pairs from column names only.",
		"reasons":    []string{"cpf", "email", "phone", "annotation"},
		"annotation": "End an output label with [pii], [sensitive] or [sensível].",
	}
}
