package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/export"
	"github.com/lealencar/lazydb/internal/privatefile"
	"github.com/lealencar/lazydb/internal/receipts"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/spf13/pflag"
)

type receiptOptions struct {
	keep                 int
	source, verification string
	before               int64
	report               string
	deliveryID           string
	trend                receipts.TrendOptions
	provenance           func(*export.Metadata) *receipts.Provenance
}

func (r *receiptOptions) flags(f *pflag.FlagSet) {
	f.StringVar(&r.source, "source", "", "Filter receipts list by producer (cli, tui or mcp)")
	f.StringVar(&r.verification, "verification", "", "Filter receipts list by verification at completion (verified or unchecked)")
	f.IntVar(&r.keep, "keep-receipts", 0, fmt.Sprintf("Retain the newest N private receipts across profiles for report, report run, report deliver, TUI or MCP exports (1–%d, off by default)", receipts.MaxKeep))
	f.Int64Var(&r.before, "before-id", 0, "List older receipts before this ID (exclusive)")
	f.StringVar(&r.deliveryID, "delivery-id", "", "Logical delivery ID for report run with --keep-receipts or report deliver percentage checks. Use --conn and reuse on retries")
	f.IntVar(&r.trend.Window, "window", receipts.DefaultWindow, "Maximum prior deliveries in the receipts trend median (3–30)")
	f.IntVar(&r.trend.WarnRows, "warn-rows", 0, "Warn on an absolute receipts trend change of at least this many rows (0 disables)")
	f.IntVar(&r.trend.WarnPercent, "warn-percent", receipts.DefaultWarnPercent, "Warn on an absolute receipts trend change of at least this whole percentage (0 disables)")
}

func (o options) validateReceiptFlags(f *pflag.FlagSet, duplicate string) error {
	if f.Changed("before-id") || f.Changed("source") || f.Changed("verification") {
		return errors.New("--before-id, --source and --verification require receipts list")
	}
	if f.Changed("window") || f.Changed("warn-rows") || f.Changed("warn-percent") {
		return errors.New("--window, --warn-rows and --warn-percent require receipts trend")
	}
	if f.Changed("delivery-id") && !isReportDeliver(f) && (f.Arg(0) != "report" || f.Arg(1) != "run" || !config.ValidReportName(o.receipts.deliveryID) ||
		o.name == "" || !f.Changed("keep-receipts")) {
		return errors.New("use --delivery-id ID with report run, --conn and --keep-receipts, using report naming rules for the ID")
	}
	if f.Changed("keep-receipts") && (!o.retentionAllowed(f) || duplicate != "" || o.receipts.keep < 1 || o.receipts.keep > receipts.MaxKeep) {
		return fmt.Errorf("use --keep-receipts once with a report file export, TUI or report deliver (--conn or --demo), or mcp (--grant, --policy or --discovery), with a count between 1 and %d", receipts.MaxKeep)
	}
	return nil
}

// An unavailable history store must not turn a completed report into a
// failure that callers might retry. Keep the original stdout receipt intact.
func (p printer) saveReceipt(ctx context.Context, o options, result export.Summary) {
	formats := map[string]string{
		o.csvPath: "csv", o.pdfPath: "pdf", o.htmlPath: "html", o.xlsxPath: "xlsx", o.parquetPath: "parquet",
	}
	var tags *receipts.Provenance
	if o.receipts.provenance != nil {
		tags = o.receipts.provenance(result.Metadata)
	}
	if err := receipts.Save(ctx, o.receipts.keep, o.name, o.demo, o.receipts.report, result, formats, tags); err != nil {
		fmt.Fprintln(p.err, `{"warning":"report files written but private receipt history could not be saved"}`)
	} else if o.receipts.deliveryID != "" && tags == nil {
		fmt.Fprintln(p.err, `{"warning":"receipt saved with unknown scope, unavailable for trend comparison"}`)
	}
}

var errReceiptsUsage = errors.New("use receipts list [TERM] [--conn PROFILE] [--source cli|tui|mcp] [--verification verified|unchecked] [--limit N] [--before-id ID] [--output-format FORMAT], receipts trend NAME --conn PROFILE [--window N] [--warn-rows N] [--warn-percent N], receipts paths ID or receipts clear --yes")

func (o options) browseReceipts(ctx context.Context, f *pflag.FlagSet, duplicate string, p printer) int {
	usage := func() int { return report(p.err, p.machine, 2, errReceiptsUsage) }
	only := func(names ...string) bool {
		ok := true
		f.Visit(func(flag *pflag.Flag) {
			if flag.Name != "format" && flag.Name != "json" && !slices.Contains(names, flag.Name) {
				ok = false
			}
		})
		return ok
	}
	if duplicate != "" || f.Changed("format") && o.format != "json" && (o.format != "table" || o.json) {
		return usage()
	}
	var err error
	switch f.Arg(1) {
	case "list":
		if !f.Changed("limit") {
			o.limit = receipts.DefaultLimit
		}
		if !only("limit", "before-id", "output-format", "conn", "source", "verification") || f.NArg() > 3 || f.NArg() == 3 && strings.TrimSpace(f.Arg(2)) == "" ||
			o.limit < 1 || o.limit > receipts.MaxLimit || f.Changed("before-id") && o.receipts.before < 1 {
			return usage()
		}
		filter, problem := o.historyFilter(f)
		if problem != nil {
			return report(p.err, p.machine, 2, problem)
		}
		var page receipts.Page
		page, err = receipts.List(ctx, filter)
		if err == nil {
			p.audit.Result(len(page.Receipts), page.Truncated)
			if p.machine {
				return output(p.out, p.err, page)
			}
			err = printReceipts(p.out, page)
		}
	case "trend":
		if !only("conn", "window", "warn-rows", "warn-percent") || f.NArg() != 3 || !config.ValidReportName(f.Arg(2)) ||
			o.name == "" || !o.receipts.trend.Valid() {
			return usage()
		}
		cfg, loadErr := config.Load()
		if loadErr != nil || cfg.ValidateClients() != nil {
			return report(p.err, p.machine, 1, errors.New("cannot load report profiles and client settings"))
		}
		index, resolveErr := cfg.ResolveConnection(o.name)
		if resolveErr != nil || !config.ValidPublicName(cfg.Connections[index].Name) {
			return report(p.err, p.machine, 2, errors.New("choose one saved profile with a public name or its client alias"))
		}
		profile := cfg.Connections[index].Name
		key, _ := privatefile.Key(receiptKey, false)
		var trend receipts.Trend
		trend, err = receipts.Compare(ctx, profile, f.Arg(2), receiptOwner(key, cfg, profile), o.receipts.trend)
		if err == nil {
			p.audit.Result(len(trend.Baseline), false)
			if p.machine {
				return output(p.out, p.err, trend)
			}
			err = printReceiptTrend(p.out, trend)
		}
	case "paths":
		id, parseErr := strconv.ParseInt(f.Arg(2), 10, 64)
		if !only() || f.NArg() != 3 || parseErr != nil || id < 1 {
			return usage()
		}
		var paths receipts.Paths
		paths, err = receipts.Reveal(ctx, id)
		if err == nil {
			if p.machine {
				return output(p.out, p.err, paths)
			}
			for _, file := range paths.Files {
				if _, err = fmt.Fprintf(p.out, "%s  %s  %s\n", file.Format, file.Status, render.Cell(file.Path)); err != nil {
					break
				}
			}
		}
	case "clear":
		if !only("yes") || f.NArg() != 2 || !o.yes {
			return usage()
		}
		var cleared int64
		cleared, err = receipts.Clear(ctx)
		if err == nil {
			if p.machine {
				return output(p.out, p.err, map[string]int64{"cleared": cleared})
			}
			_, err = fmt.Fprintf(p.out, "Cleared %d receipts. Report files kept.\n", cleared)
		}
	default:
		return usage()
	}
	if err != nil {
		if ctx.Err() != nil {
			err = ctx.Err()
		} else if !errors.Is(err, receipts.ErrNotFound) && !errors.Is(err, receipts.ErrNoPaths) {
			err = errors.New("cannot access private report history or write the result")
		}
		return report(p.err, p.machine, 1, err)
	}
	return 0
}

func printReceipts(out io.Writer, page receipts.Page) error {
	var b strings.Builder
	if len(page.Receipts) == 0 {
		b.WriteString("No matching report receipts.\n")
	}
	for _, r := range page.Receipts {
		source := r.Target
		if r.Profile != "" {
			source = "profile " + render.Cell(r.Profile)
		}
		if r.Report != "" {
			source += " · " + r.Report
		}
		fmt.Fprintf(&b, "#%d  %s  %s\n  %s · %s · masked columns %v\n ", r.ID, r.Time.Format(time.RFC3339), source,
			db.RowCountLabel(r.RowCount), r.Metadata.Completeness, r.Metadata.MaskedColumns)
		for _, file := range r.Files {
			fmt.Fprintf(&b, " %s (%s)", file.Format, file.Status)
		}
		b.WriteByte('\n')
		fmt.Fprintf(&b, "  %s · %s · %s\n", strings.ToUpper(r.Source), r.Metadata.Scope, r.Verification)
	}
	if page.Truncated {
		fmt.Fprintf(&b, "More matches. Continue with --before-id %d\n", page.Receipts[len(page.Receipts)-1].ID)
	}
	_, err := io.WriteString(out, b.String())
	return err
}

func receiptHistoryGuide() any {
	return map[string]any{
		"opt_in":    "--keep-receipts N on report or report run with files. Retains the newest N receipts across profiles.",
		"summaries": deliveryHistoryGuide,
		"max_keep":  receipts.MaxKeep, "default_limit": receipts.DefaultLimit, "max_limit": receipts.MaxLimit,
		"offline": []string{"receipts list [TERM]", "receipts trend NAME --conn PROFILE", "receipts paths ID", "receipts clear --yes"},
		"trend":   "Add --delivery-id ID per logical report run with --conn and --keep-receipts. Reuse on retries. Compare the latest delivery against the previous one and a rolling median with --window, --warn-rows and --warn-percent.",
	}
}

func describeRetention(form *helpForm) {
	flag := form.Flags["keep-receipts"]
	flag.Default, flag.Minimum, flag.Maximum = "", new(1), new(receipts.MaxKeep)
	form.Constraints = append(form.Constraints, "Only --keep-receipts N with file destinations records local history. Dry runs never record receipts.")
}

func describeReceipts(form *helpForm, add func(...string), schemas *schemaBuilder) {
	switch form.Name {
	case "receipts list":
		add("limit", "before-id", "output-format")
		l := form.Flags["limit"]
		l.Description = "Maximum matching receipts per page"
		l.Default, l.Minimum, l.Maximum = strconv.Itoa(receipts.DefaultLimit), new(1), new(receipts.MaxLimit)
		form.Flags["before-id"].Default, form.Flags["before-id"].Minimum = "", new(1)
		describeHistoryFilters(form, add)
		form.Result = schemas.of(receipts.Page{})
		form.Example = "lazydb receipts list --output-format csv --limit 5 --json"
	case "receipts trend":
		add("conn", "window", "warn-rows", "warn-percent")
		form.Flags["conn"].Required = true
		form.Flags["window"].Minimum, form.Flags["window"].Maximum = new(receipts.MinWindow), new(receipts.MaxWindow)
		form.Flags["warn-rows"].Minimum, form.Flags["warn-percent"].Minimum = new(0), new(0)
		form.Constraints = []string{
			"Resolve an exact public profile or client alias offline. Use --delivery-id with --keep-receipts on report run. Only the newest receipt per delivery counts. Unknown scope or an incomplete latest receipt prevents comparison.",
			"Use complete prior deliveries with matching target, template, typed filters, limit and masks. A median requires three. A nonzero threshold triggers on either direction, against either reference. Zero references have no percentage.",
		}
		form.Result = schemas.of(receipts.Trend{})
		if schemas.err == nil {
			form.Result.Properties["status"].Enum = []any{"no_history", "unknown_scope", "incomplete", "insufficient_history", "compared"}
		}
		form.Example = "lazydb receipts trend orders --conn reader --window 5 --warn-percent 25 --json"
	case "receipts paths":
		form.Result = schemas.of(receipts.Paths{})
		form.Example = "lazydb receipts paths 1 --json"
	case "receipts clear":
		add("yes")
		form.Flags["yes"].Required = true
		form.Result = object(properties{"cleared": {Type: "integer", Minimum: new(0.0)}})
		form.Example = "lazydb receipts clear --yes --json"
	}
}
