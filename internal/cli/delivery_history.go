package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/export"
	"github.com/lealencar/lazydb/internal/mcpserver"
	"github.com/lealencar/lazydb/internal/receipts"
	"github.com/spf13/pflag"
)

var historyFormats = slices.Concat(reportFormats, []string{"json", "markdown", "zip"})
var historySources = []string{"cli", "tui", "mcp"}
var historyVerification = []string{"verified", "unchecked"}

const deliveryHistoryGuide = "Use --keep-receipts N on report deliver or at TUI launch with --conn or --demo, or on mcp with --policy, --discovery or --grant. New summaries contain no paths. History is off by default and never grants a tool."

func (o options) retentionAllowed(f *pflag.FlagSet) bool {
	switch f.Arg(0) {
	case "mcp":
		return o.policyPath != "" || o.discoveryPath != "" || o.grant.id != ""
	case "":
		return o.name != "" || o.demo
	case "report":
		if isReportDeliver(f) {
			return o.demo || o.name != ""
		}
		return !reportDiscovery(f) && f.Arg(1) != "preview" && o.writesFiles()
	}
	return false
}

func (o options) historyFilter(f *pflag.FlagSet) (receipts.Filter, error) {
	filter := receipts.Filter{Term: f.Arg(2), Source: o.receipts.source, Verification: o.receipts.verification, Formats: o.outputFormats, Limit: o.limit, Before: o.receipts.before}
	if f.Changed("source") && !slices.Contains(historySources, filter.Source) ||
		f.Changed("verification") && !slices.Contains(historyVerification, filter.Verification) {
		return receipts.Filter{}, errReceiptsUsage
	}
	for i, format := range filter.Formats {
		if !slices.Contains(historyFormats, format) || slices.Contains(filter.Formats[:i], format) {
			return receipts.Filter{}, errReceiptsUsage
		}
	}
	if f.Changed("conn") {
		cfg, err := config.Load()
		if err != nil || cfg.ValidateClients() != nil {
			return receipts.Filter{}, errReceiptsUsage
		}
		i, err := cfg.ResolveConnection(o.name)
		if err != nil || !config.ValidPublicName(cfg.Connections[i].Name) {
			return receipts.Filter{}, errors.New("choose one public saved profile or client alias to filter receipts")
		}
		filter.Profile = cfg.Connections[i].Name
	}
	return filter, nil
}

func describeHistoryFilters(form *helpForm, add func(...string)) {
	add("conn", "source", "verification")
	form.Flags["source"].Enum = historySources
	form.Flags["verification"].Enum = historyVerification
	form.Flags["output-format"].Enum = historyFormats
	form.Flags["output-format"].Description = "Require each format, including ZIP and its contained document formats"
	form.Constraints = []string{"Search a substring of profile, target, scope or template. --conn resolves one exact public profile or client alias offline. To continue a truncated page, pass its last ID to --before-id. A not_recorded file status means no paths were retained."}
}

func historyWarning(w io.Writer) {
	fmt.Fprintln(w, `{"warning":"export succeeded but private delivery history could not be saved"}`)
}

func (o options) mcpHistory(ctx context.Context, stderr io.Writer) context.Context {
	if o.receipts.keep == 0 {
		return ctx
	}
	return mcpserver.WithReportHistory(ctx, o.receipts.keep, func() { historyWarning(stderr) })
}

func (p printer) saveDelivery(ctx context.Context, o options, name string, r export.DeliveryReceipt) {
	if o.receipts.keep == 0 || !r.Verified {
		return
	}
	d := receipts.Delivery{Profile: o.name, Demo: o.demo, Report: name, Source: "cli", RowCount: r.RowCount, Metadata: r.Metadata, Formats: []string{"zip"}}
	for _, file := range r.Files {
		d.Formats = append(d.Formats, file.Format)
	}
	if d.Save(ctx, o.receipts.keep, r.SHA256) != nil {
		historyWarning(p.err)
	}
}
