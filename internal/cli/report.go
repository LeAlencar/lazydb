package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/export"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/spf13/pflag"
)

func (o options) writesFiles() bool {
	return o.bundle.ZIP != "" || o.outputDir != "" || o.csvPath != "" || o.pdfPath != "" || o.htmlPath != "" || o.xlsxPath != "" || o.parquetPath != ""
}

func (o options) validateRequireComplete(f *pflag.FlagSet, args []string, duplicate string) error {
	// A missing flag value (e.g. --csv --require-complete) must never
	// silently disable the guard. Honor positional arguments after --.
	if at := f.ArgsLenAtDash(); at >= 0 {
		args = args[:len(args)-(f.NArg()-at)]
	}
	seen := false
	for _, arg := range args {
		if name, _, _ := strings.Cut(arg, "="); name == "--require-complete" {
			if seen || !f.Changed("require-complete") {
				return errors.New("invalid or misplaced --require-complete flag")
			}
			seen = true
		}
	}
	if !seen {
		return nil
	}
	supported := f.Arg(0) == "render" || f.Arg(0) == "report" && !reportDiscovery(f) && f.Arg(1) != "preview" ||
		f.Arg(0) == "batch" && (f.Arg(1) == "report" || f.Arg(1) == "deliver")
	if !supported || !o.writesFiles() || duplicate != "" {
		return errors.New("use --require-complete once with report, report run, report deliver, batch report, batch deliver or render and file destinations")
	}
	return nil
}

var receiptFields = []string{"row_count", "truncated", "files", "metadata"}

func receiptGuide() any {
	return map[string]string{
		"scope":            "query_result for report, run_report and propose_export, supplied_rows for render",
		"completeness":     "complete, incomplete or unknown. Render relies on the producer's truncated flag.",
		"limit":            "Row cap for each file, including chart defaults and MCP policy. Zero means uncapped.",
		"max_bytes":        "Combined output byte budget when configured by MCP policy",
		"input_truncated":  "Present only when the supplied result declares truncated",
		"output_truncated": "The local row cap omitted at least one row",
		"masked_columns":   "Zero-based output column indexes masked in every file",
	}
}

func reportGuide() any {
	return map[string]any{
		"read_only": true, "unlimited_by_default": true,
		"outputs": []string{"--csv", "--pdf", "--html", "--xlsx", "--parquet", "--chart"},
		"result":  receiptFields,
		"history": receiptHistoryGuide(),
		"manifest": map[string]any{
			"version": 1, "create": "--manifest FILE beside all report or report run files",
			"verify":  "report verify MANIFEST [NAME ...] [--require-mask INDEX]...",
			"offline": true, "result": verifyRule,
		},
		"deliver": deliveryGuide(),
		"package": packageGuide(),
		"bundle": map[string]any{
			"offline": true, "usage": bundleCommand.Args, "formats": reportFormats,
			"review": bundleReview, "max_receipt_bytes": export.MaxBundleReceiptBytes,
			"result": "Version 1 inventory with report metadata, selected files, summary, sizes and SHA-256 checksums",
		},
		"dry_run": map[string]any{
			"commands": []string{"report --dry-run", "report run NAME --dry-run", "report deliver NAME --dry-run"},
			"offline":  true,
			"result":   "Plan with formats, destination, mask_count, parameter_count, limit (0 means unlimited), verified and deferred checks. No connection, files or audit record.",
		},
	}
}

func reportThemeGuide() any {
	return map[string]any{
		"usage":         "--report-theme FILE with HTML output on report, report run, report deliver, report package, batch report, batch deliver or render",
		"client":        "Set clients[].report_theme to a local NAME.json in the reports directory beside config.json.",
		"preview":       "Pipe sample rows to render --client NAME --html NEW.html",
		"precedence":    "--report-theme replaces the preset theme, which replaces the client theme. A nonempty --title overrides the selected title.",
		"columns":       "Exact labels mapped to date, number or currency. Only HTML table cells change. Currency requires an ISO 4217 code.",
		"language":      []string{"en-US", "pt-BR"},
		"date_format":   []string{"YYYY-MM-DD", "MM/DD/YYYY", "DD/MM/YYYY"},
		"number_format": []string{"1,234.56", "1.234,56"},
		"example": map[string]any{
			"version": 1, "brand": "Harbor & Field", "title": "Orders", "subtitle": "By city",
			"primary": "#173653", "accent": "#ed7849", "footer": "Operations team",
			"language": "en-US", "currency": "USD", "columns": map[string]string{"total": "currency", "placed": "date"},
		},
		"logo":      "Optional PNG filename beside the local JSON file",
		"max_bytes": export.MaxReportThemeBytes, "max_logo_bytes": export.MaxLogoBytes,
		"max_logo_side": export.MaxLogoSide,
	}
}

func (o options) reportOptions() export.Options {
	opts := export.Options{
		Manifest:        o.manifestPath,
		Contract:        o.contract,
		Mask:            o.mask,
		CSV:             o.csvPath,
		PDF:             o.pdfPath,
		HTML:            o.htmlPath,
		XLSX:            o.xlsxPath,
		Parquet:         o.parquetPath,
		Title:           o.title,
		Theme:           o.reportTheme,
		Limit:           o.limit,
		RequireComplete: o.requireComplete,
	}
	if o.chart.Kind != "" {
		opts.Chart = &o.chart
	}
	return opts
}

// Without files the chart itself goes to stdout. File receipts omit data and
// connection details, and only an interactive session receives progress.
func (p printer) reportFiles(ctx context.Context, pool db.Backend, sql string, o options, args ...any) error {
	if !o.writesFiles() {
		data, err := export.ReadBounded(ctx, pool, sql, o.limit, o.mask, args...)
		if err != nil {
			return err
		}
		if err := o.contract.Check(ctx, data); err != nil {
			return err
		}
		p.audit.Result(len(data.Rows), data.Truncated)
		return p.printChart(data, o.chart)
	}
	opts := o.reportOptions()
	opts.Args = args
	if !p.machine && isTerminal(p.err) {
		last := time.Now()
		opts.Progress = func(rows int) {
			if time.Since(last) >= time.Second {
				fmt.Fprintf(p.err, "Writing report · %s\n", db.RowCountLabel(rows))
				last = time.Now()
			}
		}
	}
	result, err := export.Report(ctx, pool, sql, opts)
	if err != nil {
		return err
	}
	if err := p.receipt(result, "truncated by --limit"); err != nil {
		return err
	}
	if o.receipts.keep > 0 {
		p.saveReceipt(ctx, o, result)
	}
	return nil
}

func (p printer) receipt(result export.Summary, truncated string) error {
	p.audit.Result(result.RowCount, result.Truncated)
	if p.machine {
		return json.NewEncoder(p.out).Encode(result)
	}
	status := "complete"
	if result.Truncated {
		status = truncated
	}
	if _, err := fmt.Fprintf(p.out, "%s · %s\n", db.RowCountLabel(result.RowCount), status); err != nil {
		return err
	}
	for _, file := range result.Files {
		if _, err := fmt.Fprintln(p.out, render.Cell(file)); err != nil {
			return err
		}
	}
	if result.Manifest != "" {
		_, err := fmt.Fprintln(p.out, "Manifest", render.Cell(result.Manifest))
		return err
	}
	return nil
}
