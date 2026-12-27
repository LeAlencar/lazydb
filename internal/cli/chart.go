package cli

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/lealencar/lazydb/internal/chart"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/spf13/pflag"
)

func chartGuide() any {
	return map[string]any{
		"commands":      []string{"report", "report run", "render"},
		"types":         []string{"bar", "line", "auto"},
		"mapping":       "Set --x LABEL and --y MEASURE by exact name for line or bar. Auto skips ambiguous data. Optional --unit TEXT.",
		"outputs":       "Terminal text or --html with a data table. All requested files use the same bounded rows.",
		"default_limit": defaultLimit, "max_rows": chart.MaxRows,
	}
}

func (o options) validateChart(f *pflag.FlagSet, cmd string) error {
	if !f.Changed("chart") && !f.Changed("x") && !f.Changed("y") && !f.Changed("unit") {
		return nil
	}
	if (cmd != "render" && cmd != "report") || o.interactive {
		return errors.New("use --chart with non-interactive render or report")
	}
	if err := o.chart.Validate(); err != nil {
		return err
	}
	if o.limit > chart.MaxRows {
		return fmt.Errorf("charts support --limit up to %d", chart.MaxRows)
	}
	if o.htmlPath == "" && !slices.Contains(o.outputFormats, "html") && (o.writesFiles() || o.json || o.format == "json") {
		return errors.New("chart file output or JSON receipts require --html")
	}
	return nil
}

func (p printer) printChart(data *db.QueryResult, spec chart.Spec) error {
	plot, err := chart.New(spec, data)
	if err != nil {
		return err
	}
	var text string
	if plot != nil {
		text = plot.Terminal(p.width)
	} else {
		var b strings.Builder
		table := render.NewGrid(data).Table(max(p.width, 8), false)
		for line := range strings.SplitSeq(chart.Skipped+"\n"+table, "\n") {
			b.WriteString(ansi.Truncate(line, p.width, "…"))
			b.WriteByte('\n')
		}
		text = b.String()
	}
	_, err = fmt.Fprintln(p.out, text+ansi.Hardwrap(data.Summary(), max(p.width, 1), true))
	return err
}
