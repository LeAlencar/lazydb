package cli

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/lealencar/lazydb/internal/errcode"
	"github.com/lealencar/lazydb/internal/mcpserver"
	"github.com/spf13/pflag"
)

const mcpRecoveryHelp = "For run_report and propose_export, optionally set request_id to Unix seconds, a hyphen and 32 random lowercase hex digits. After response loss use recover_only: true with identical inputs and authorization within 24 hours. Operators can check mcp receipt REQUEST_ID offline."

func describeMCPReceipt(form *helpForm, schemas *schemaBuilder) {
	form.Result = schemas.of(mcpserver.ExportOutcome{})
	form.Result.Properties["status"].Enum = []any{"completed", "failed", "in_progress", "indeterminate", "unknown", "expired"}
	form.Constraints = []string{mcpRecoveryHelp,
		"Only completed has a receipt. Only failed confirms cleanup. Never retry an unknown, expired or indeterminate outcome without reconciling the files."}
	form.Example = "lazydb mcp receipt 1700000000-eacaee31d9134e1080636839dff74307 --json"
}

func (o options) mcpReceipt(ctx context.Context, f *pflag.FlagSet, duplicate string, parseErr error, p printer) int {
	invalid := parseErr != nil || duplicate != "" || f.NArg() != 3
	f.Visit(func(flag *pflag.Flag) {
		if flag.Name != "json" && flag.Name != "format" {
			invalid = true
		}
	})
	if invalid || f.Changed("format") && o.format != "json" && (o.format != "table" || o.json) {
		return report(p.err, p.machine, 2, errors.New("use mcp receipt REQUEST_ID with --json or --format table"))
	}
	r, err := mcpserver.LookupExport(ctx, f.Arg(2))
	if err != nil {
		if errcode.Classify(err, errcode.Failed) == errcode.InvalidInput {
			return report(p.err, p.machine, 2, err)
		}
		return report(p.err, p.machine, 1, err)
	}
	if p.machine {
		return output(p.out, p.err, r)
	}
	line := fmt.Sprintf("%s  expires %s", r.Status, r.ExpiresAt.Format(time.RFC3339))
	if r.Tool != "" {
		line += "  " + r.Tool + "  " + r.FileID
	}
	if s := r.Receipt; s != nil {
		line += fmt.Sprintf("\n%d rows  %s  masked columns %v  files %v", s.RowCount, s.Metadata.Completeness, s.Metadata.MaskedColumns, s.Files)
	}
	if _, err := fmt.Fprintln(p.out, line); err != nil {
		return report(p.err, false, 1, errors.New("could not write MCP receipt"))
	}
	return 0
}
