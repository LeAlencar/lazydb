package cli

import (
	"context"
	"fmt"
	"io"
	"os"

	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/errcode"
	"github.com/lealencar/lazydb/internal/export"
	"github.com/lealencar/lazydb/internal/rowdata"
)

func renderGuide() any {
	return map[string]any{
		"offline": true,
		"paged": map[string]any{
			"requires":         []string{"--interactive", "--file PATH"},
			"input":            []string{"json", "jsonl", "csv", "parquet"},
			"columns":          "Repeat --column for exact labels in display order. Duplicate labels select every occurrence. Masks apply before selection and search.",
			"validation":       "Local regular file only. Read on demand, partial until EOF for text. JSON envelopes require columns before rows.",
			"max_page_rows":    rowdata.PageRows,
			"max_record_bytes": rowdata.MaxRecordBytes,
		},
		"input":               []string{"json", "jsonl", "csv"},
		"json":                "query --json result or array of flat objects, preserve field order from the first row",
		"jsonl":               "one flat object per line, with the same fields on every row",
		"csv":                 "UTF-8 with a header, all values are text",
		"source":              "stdin or --file",
		"file_result":         receiptFields,
		"outputs":             []string{"table", "json", "--csv", "--pdf", "--html", "--xlsx", "--parquet", "--chart", "--interactive"},
		"interactive":         "Browse all supplied rows by default, after --limit and --mask. Requires terminal output and a controlling terminal for piped input. Incompatible with JSON output and file destinations.",
		"default_table_limit": defaultLimit,
		"max_bytes":           rowdata.MaxBytes,
		"max_rows":            rowdata.MaxRows,
		"max_cells":           rowdata.MaxCells,
		"max_columns":         rowdata.MaxColumns,
		"max_label_bytes":     rowdata.MaxLabelBytes,
	}
}

// Only a client theme preview needs config. No keyring or database access.
// Only the paged viewer can display rows before validation finishes.
func (p printer) offlineRows(ctx context.Context, cmd string, o options, in io.Reader) int {
	fail := func(code int, err error) int { return report(p.err, p.machine, code, err) }
	if o.paged {
		return p.browseFile(ctx, in, o)
	}
	source := in
	if o.file != "" && o.file != "-" {
		f, err := os.Open(o.file)
		if err != nil {
			return fail(1, errcode.Redact(err, fmt.Sprintf("cannot open %s input file", cmd)))
		}
		defer f.Close()
		source = f
	} else if (o.file == "" || o.interactive) && isTerminal(in) {
		return fail(2, fmt.Errorf("pipe data to %s or supply --file PATH", cmd))
	}
	input, err := rowdata.ReadInput(ctx, source, o.input)
	if err != nil {
		if ctx.Err() != nil {
			return fail(1, ctx.Err())
		}
		return fail(2, err)
	}
	if o.suggestions.review {
		return p.maskReview(input.Columns, o.mask)
	}
	if o.writesFiles() {
		opts := o.reportOptions()
		opts.InputTruncationKnown = input.TruncationKnown
		result, err := export.Snapshot(ctx, &input.QueryResult, opts)
		if err != nil {
			return p.exportError(1, err)
		}
		if err := p.receipt(result, "truncated"); err != nil {
			return p.exportError(1, err)
		}
		return 0
	}
	data, _ := input.Limited(o.limit)
	if cmd == "stats" {
		return p.stats(ctx, o, func(consume func(*db.QueryResult) error) (bool, error) {
			return data.Truncated, consume(data)
		})
	}
	data, err = o.mask.Apply(data)
	if err != nil {
		return fail(1, err)
	}
	if err := o.contract.Check(ctx, data); err != nil {
		return fail(1, err)
	}
	p.audit.Result(len(data.Rows), data.Truncated)
	if o.chart.Kind != "" {
		if err := p.printChart(data, o.chart); err != nil {
			return fail(1, err)
		}
		return 0
	}
	if o.interactive {
		return p.browseTerminal(ctx, in, "render", newRenderView(data, o.input))
	}
	if p.machine {
		if err := export.WriteJSON(p.out, data); err != nil {
			return fail(1, err)
		}
		return 0
	}
	if err := p.table(data); err != nil {
		return fail(1, err)
	}
	if _, err := fmt.Fprintf(p.out, "\n%s\n", data.Summary()); err != nil {
		return fail(1, err)
	}
	return 0
}
