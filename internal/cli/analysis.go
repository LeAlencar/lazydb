package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/lealencar/lazydb/internal/analysis"
	"github.com/lealencar/lazydb/internal/errcode"
	"github.com/lealencar/lazydb/internal/export"
	"github.com/lealencar/lazydb/internal/rowdata"
	"github.com/spf13/pflag"
)

var errAnalysisUsage = errors.New("use analysis save [--mask LABEL] [--ttl DURATION] with positional JSON on stdin, analysis inspect ID, analysis read ID, analysis delete ID or analysis prune")

const analysisInput = "Trusted positional JSON on stdin with columns, rows, optional row_count and explicit truncated. Other envelope fields are discarded. Repeat --mask to redact all matching labels before saving. No profile masks apply."

func analysisGuide() any {
	return map[string]any{
		"offline": true, "input": analysisInput, "max_input_bytes": rowdata.MaxBytes,
		"max_result_bytes": analysis.MaxBytes, "max_results": analysis.MaxResults,
		"default_ttl_seconds": int(analysis.DefaultTTL.Seconds()), "max_ttl_seconds": int(analysis.MaxTTL.Seconds()),
		"reuse": "analysis inspect ID returns metadata only. Pipe analysis read ID --json into render or stats. Keep partial results marked truncated.",
		"open":  "Use lazydb open ID to browse the saved rows in a terminal. Add --json for metadata only. Never reruns SQL.",
	}
}

type analysisDeletion struct {
	Deleted int64 `json:"deleted"`
}

func describeAnalysis(form *helpForm, add func(...string), schemas *schemaBuilder) {
	const id = "0123456789abcdef0123456789abcdef"
	form.Example = "lazydb " + form.Name + " " + id + " --json"
	form.Constraints = []string{"Offline, local to this user. Use the exact ID returned by analysis save. masked_columns are zero-based indexes."}
	switch form.Name {
	case "analysis save":
		add("mask", "ttl")
		form.Flags["ttl"].Default = analysis.DefaultTTL.String()
		form.Constraints = []string{analysisInput, fmt.Sprintf("Use render input bounds. Up to %d encoded bytes per result and %d active results. Expired results are pruned on save.", analysis.MaxBytes, analysis.MaxResults)}
		form.Example = "lazydb analysis save --mask email --ttl 10m --json"
		form.Result = schemas.of(analysis.Metadata{})
	case "analysis inspect":
		form.Result = schemas.of(analysis.Metadata{})
	case "open":
		form.Outputs = []string{"interactive", "json"}
		form.Flags["format"].Enum = []string{"json"}
		form.Constraints = append(form.Constraints, "Requires terminal output unless --json or --format json is explicit. JSON returns metadata only, without labels or cells. Never executes SQL.")
		form.Result = schemas.of(analysis.Metadata{})
	case "analysis read":
		form.Constraints = append(form.Constraints, "JSON returns every saved row in positional order. Tables preview up to 200 rows. Check truncated before reuse.")
		form.Result = rowsSchema(false)
	case "analysis delete", "analysis prune":
		if form.Name == "analysis prune" {
			form.Example = "lazydb analysis prune --json"
			form.Constraints = []string{"Delete only expired local analyses."}
		}
		form.Result = schemas.of(analysisDeletion{})
	}
}

func analysisFailure(ctx context.Context, p printer, err error) int {
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	if errcode.Classify(err, errcode.Failed) == errcode.InvalidInput {
		return report(p.err, p.machine, 2, err)
	}
	return report(p.err, p.machine, 1, err)
}

func (o options) analysis(ctx context.Context, f *pflag.FlagSet, duplicate string, in io.Reader, p printer) int {
	usage := func() int { return report(p.err, p.machine, 2, errAnalysisUsage) }
	sub, id := f.Arg(1), f.Arg(2)
	invalid := duplicate != "" || f.Changed("format") && o.format != "json" && (o.format != "table" || o.json)
	f.Visit(func(flag *pflag.Flag) {
		if flag.Name != "json" && flag.Name != "format" && !(sub == "save" && (flag.Name == "mask" || flag.Name == "ttl")) {
			invalid = true
		}
	})
	want := 3
	if sub == "save" || sub == "prune" {
		want = 2
	}
	if invalid || f.NArg() != want {
		return usage()
	}
	var meta analysis.Metadata
	var err error
	switch sub {
	case "save":
		if isTerminal(in) || in == nil {
			return usage()
		}
		mask, parseErr := export.ParseMask(o.maskArgs)
		if parseErr != nil {
			return report(p.err, p.machine, 2, parseErr)
		}
		ttl := analysis.DefaultTTL
		if f.Changed("ttl") {
			ttl = o.grant.ttl
		}
		meta, err = analysis.Save(ctx, in, mask, ttl)
	case "inspect", "read":
		m, rows, readErr := analysis.Read(ctx, id)
		if readErr != nil {
			return analysisFailure(ctx, p, readErr)
		}
		meta = m
		if sub == "read" {
			if !p.machine {
				rows, _ = rows.Limited(defaultLimit)
			}
			p.audit.Result(len(rows.Rows), rows.Truncated)
			if p.machine {
				err = export.WriteJSON(p.out, rows)
			} else if err = p.table(rows); err == nil {
				_, err = fmt.Fprintf(p.out, "\n%s\n", rows.Summary())
			}
			if err != nil {
				return report(p.err, p.machine, 1, errors.New("cannot write saved rows"))
			}
			return 0
		}
	case "delete", "prune":
		var n int64 = 1
		if sub == "delete" {
			err = analysis.Delete(ctx, id)
		} else {
			n, err = analysis.Prune(ctx)
		}
		if err != nil {
			return analysisFailure(ctx, p, err)
		}
		if p.machine {
			return output(p.out, p.err, analysisDeletion{n})
		}
		if _, err := fmt.Fprintf(p.out, "Deleted %d saved result(s)\n", n); err != nil {
			return report(p.err, false, 1, err)
		}
		return 0
	default:
		return usage()
	}
	if err != nil {
		return analysisFailure(ctx, p, err)
	}
	p.audit.Result(meta.RowCount, meta.Truncated)
	if p.machine {
		return output(p.out, p.err, meta)
	}
	_, err = fmt.Fprintf(p.out, "%s  %d rows · %s · masked columns %v\nCaptured %s · expires %s\n",
		meta.ID, meta.RowCount, meta.Completeness, meta.MaskedColumns, meta.CapturedAt.Format(time.RFC3339), meta.ExpiresAt.Format(time.RFC3339))
	if err != nil {
		return report(p.err, false, 1, err)
	}
	return 0
}
