package cli

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"

	"github.com/lealencar/lazydb/internal/errcode"
	"github.com/lealencar/lazydb/internal/export"
	"github.com/spf13/pflag"
)

var bundleCommand = command{"report bundle", "--receipt FILE --include FILE... --zip NEW.zip", "Package selected exports offline with a summary and SHA-256 inventory. Repeat --include for each file"}
var errBundleUsage = errors.New("use report bundle --receipt FILE --include FILE [--include FILE ...] --zip NEW.zip [--reviewed-status incomplete|unknown]")

type bundleOptions export.BundleOptions

var bundleFlags = []string{"receipt", "include", "zip", "reviewed-status"}

func (b *bundleOptions) flags(f *pflag.FlagSet) {
	f.StringVar(&b.Receipt, "receipt", "", "Local JSON file receipt for report bundle (maximum 1 MiB)")
	f.StringArrayVar(&b.Include, "include", nil, "Existing reviewed export for report bundle, exactly as listed in the receipt (repeat once per format)")
	f.StringVar(&b.ZIP, "zip", "", "New local ZIP destination for report bundle, report deliver or report package")
	f.StringVar(&b.ReviewedStatus, "reviewed-status", "", "Acknowledge an incomplete or unknown result after review for report bundle")
}

func (o options) reportBundle(ctx context.Context, f *pflag.FlagSet, duplicate string, p printer) int {
	var extra bool
	f.Visit(func(flag *pflag.Flag) {
		if flag.Name != "format" && flag.Name != "json" && !slices.Contains(bundleFlags, flag.Name) {
			extra = true
		}
	})
	b := o.bundle
	if extra || duplicate != "" || f.NArg() != 2 || b.Receipt == "" || b.ZIP == "" ||
		len(b.Include) == 0 || len(b.Include) > len(reportFormats) || slices.Contains(b.Include, "") ||
		f.Changed("reviewed-status") && b.ReviewedStatus != "incomplete" && b.ReviewedStatus != "unknown" ||
		f.Changed("format") && o.format != "json" && (o.format != "table" || o.json) {
		return report(p.err, p.machine, 2, errBundleUsage)
	}
	inventory, err := export.Bundle(ctx, export.BundleOptions(b))
	if err != nil {
		code := 1
		if errcode.Classify(err, errcode.Failed) == errcode.InvalidInput {
			code = 2
		}
		return report(p.err, p.machine, code, err)
	}
	p.audit.Result(inventory.RowCount, inventory.Truncated)
	if p.machine {
		err = json.NewEncoder(p.out).Encode(inventory)
	} else {
		_, err = io.WriteString(p.out, inventory.SummaryText())
	}
	if err != nil {
		return report(p.err, p.machine, 1, errors.New("ZIP written but could not write the bundle result to stdout"))
	}
	return 0
}

const bundleReview = "For incomplete or unknown results, review the files and pass --reviewed-status matching metadata.completeness. Omit it for complete results."

func describeBundle(form *helpForm, add func(...string), schemas *schemaBuilder) {
	add(bundleFlags...)
	for _, name := range []string{"receipt", "include", "zip"} {
		form.Flags[name].Required = true
	}
	form.Flags["reviewed-status"].Enum = []string{"incomplete", "unknown"}
	form.Files = []string{"zip"}
	form.Constraints = []string{
		"Use one JSON file receipt and exact local paths, without symlinks or parent traversal. Select at most one .csv, .pdf, .html, .xlsx or .parquet file per format.",
		bundleReview,
		"Copies files unchanged. The receipt cannot prove their contents or masking. JSON returns the path-free version 1 inventory.",
	}
	form.Result = schemas.of(export.BundleInventory{})
	form.Example = "lazydb report bundle --receipt orders.json --include orders.csv --include orders.html --zip delivery.zip --json"
}
