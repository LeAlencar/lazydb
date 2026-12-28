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

	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/export"
	"github.com/lealencar/lazydb/internal/receipts"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/spf13/pflag"
)

type receiptOptions struct {
	keep   int
	before int64
	report string
}

func (r *receiptOptions) flags(f *pflag.FlagSet) {
	f.IntVar(&r.keep, "keep-receipts", 0, fmt.Sprintf("Save this report or report run receipt privately and keep the newest N across all profiles (1–%d, off by default)", receipts.MaxKeep))
	f.Int64Var(&r.before, "before-id", 0, "List older receipts before this ID (exclusive)")
}

func (o options) validateReceiptFlags(f *pflag.FlagSet, duplicate string) error {
	if f.Changed("before-id") {
		return errors.New("--before-id requires receipts list")
	}
	if f.Changed("keep-receipts") && (f.Arg(0) != "report" || reportDiscovery(f) || f.Arg(1) == "preview" ||
		!o.writesFiles() || duplicate != "" || o.receipts.keep < 1 || o.receipts.keep > receipts.MaxKeep) {
		return fmt.Errorf("use --keep-receipts once with report or report run, file outputs and a count between 1 and %d", receipts.MaxKeep)
	}
	return nil
}

// An unavailable history store must not turn a completed report into a
// failure that callers might retry. Keep the original stdout receipt intact.
func (p printer) saveReceipt(ctx context.Context, o options, result export.Summary) {
	formats := map[string]string{
		o.csvPath: "csv", o.pdfPath: "pdf", o.htmlPath: "html", o.xlsxPath: "xlsx", o.parquetPath: "parquet",
	}
	if err := receipts.Save(ctx, o.receipts.keep, o.name, o.demo, o.receipts.report, result, formats); err != nil {
		fmt.Fprintln(p.err, `{"warning":"report files written but private receipt history could not be saved"}`)
	}
}

var errReceiptsUsage = errors.New("use receipts list [TERM] [--limit N] [--before-id ID] [--output-format FORMAT], receipts paths ID or receipts clear --yes")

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
		if !only("limit", "before-id", "output-format") || f.NArg() > 3 || f.NArg() == 3 && strings.TrimSpace(f.Arg(2)) == "" ||
			o.limit < 1 || o.limit > receipts.MaxLimit || f.Changed("before-id") && o.receipts.before < 1 ||
			f.Changed("output-format") && !validReportFormats(o.outputFormats) {
			return usage()
		}
		var page receipts.Page
		page, err = receipts.List(ctx, receipts.Filter{Term: f.Arg(2), Formats: o.outputFormats, Limit: o.limit, Before: o.receipts.before})
		if err == nil {
			p.audit.Result(len(page.Receipts), page.Truncated)
			if p.machine {
				return output(p.out, p.err, page)
			}
			err = printReceipts(p.out, page)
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
		} else if !errors.Is(err, receipts.ErrNotFound) {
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
	}
	if page.Truncated {
		fmt.Fprintf(&b, "More matches. Continue with --before-id %d\n", page.Receipts[len(page.Receipts)-1].ID)
	}
	_, err := io.WriteString(out, b.String())
	return err
}

func receiptHistoryGuide() any {
	return map[string]any{
		"opt_in":   "--keep-receipts N on report or report run with files. Retains the newest N receipts across profiles.",
		"max_keep": receipts.MaxKeep, "default_limit": receipts.DefaultLimit, "max_limit": receipts.MaxLimit,
		"offline": []string{"receipts list [TERM]", "receipts paths ID", "receipts clear --yes"},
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
		form.Flags["output-format"].Enum = reportFormats
		form.Constraints = []string{"Case-insensitive substring of profile, target or template. Require every requested format once. To continue a truncated page, pass its last ID to --before-id. Paths are withheld."}
		form.Result = schemas.of(receipts.Page{})
		form.Example = "lazydb receipts list --output-format csv --limit 5 --json"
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
