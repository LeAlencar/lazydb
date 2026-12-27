package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/export"
	"github.com/lealencar/lazydb/internal/render"
)

func (o options) writesFiles() bool {
	return o.csvPath != "" || o.htmlPath != "" || o.xlsxPath != ""
}

func reportThemeGuide() any {
	return map[string]any{
		"usage": "--report-theme FILE with --html on report, report run or render",
		"example": map[string]any{
			"version": 1, "brand": "Harbor & Field", "title": "Orders", "subtitle": "By city",
			"primary": "#173653", "accent": "#ed7849", "footer": "Operations team",
		},
		"logo":      "Optional PNG filename beside the local JSON file",
		"max_bytes": export.MaxReportThemeBytes, "max_logo_bytes": export.MaxLogoBytes,
		"max_logo_side": export.MaxLogoSide,
	}
}

func (o options) reportOptions() export.Options {
	return export.Options{
		Mask:  o.mask,
		CSV:   o.csvPath,
		HTML:  o.htmlPath,
		XLSX:  o.xlsxPath,
		Title: o.title,
		Theme: o.reportTheme,
		Limit: o.limit,
	}
}

// Keep stdout machine-readable. Only an interactive session receives progress,
// and no result values or connection details appear in the receipt.
func (p printer) reportFiles(ctx context.Context, pool db.Backend, sql string, o options, args ...any) error {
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
	return p.receipt(result, "truncated by --limit")
}

func (p printer) receipt(result export.Summary, truncated string) error {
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
	return nil
}
