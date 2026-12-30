package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/errcode"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/reporttemplate"
	"github.com/spf13/pflag"
)

var batchCheckCommand = command{"batch check", "NAME (--clients A,B | --target PROFILE ...)", "Check declared report requirements against live catalogs without running the SQL or sampling rows"}

func batchUsage(f *pflag.FlagSet) error {
	if f.Arg(1) == "check" {
		return errors.New("use batch check NAME with --clients A,B or --target PROFILE, see lazydb help batch check --json")
	}
	return errBatchUsage
}

func describeBatchCheck(form *helpForm, schemas *schemaBuilder) {
	form.Constraints = append(form.Constraints,
		fmt.Sprintf("Provide reports/NAME.sql and reports/NAME.requirements.toml with 1–%d [[require]] entries containing schema, table, column and optional type. Match catalog spelling exactly.", reporttemplate.MaxRequirements),
		"Live metadata only. No parameters, report SQL execution, samples or exports. Use batch report --dry-run for offline planning.",
		"Exit 1 with results on stdout if any target is incompatible or unknown. Missing objects may be invisible to the selected role.")
	form.Result = schemas.of(batchCheckResult{})
	if schemas.err == nil {
		form.Result.Properties["targets"].Items.Properties["status"].Enum = []any{"compatible", "incompatible", "unknown"}
	}
	form.Example = "lazydb batch check sales --target north-dev --json"
}

type batchCheckResult struct {
	Report       string           `json:"report"`
	Requirements int              `json:"requirements"`
	Concurrency  int              `json:"concurrency"`
	Timeout      string           `json:"timeout"`
	Compatible   int              `json:"compatible"`
	Incompatible int              `json:"incompatible"`
	Unknown      int              `json:"unknown"`
	Targets      []batchCheckItem `json:"targets"`
}

type batchCheckItem struct {
	Client     string             `json:"client"`
	Profile    string             `json:"profile"`
	Production bool               `json:"production"`
	Status     string             `json:"status"`
	Reasons    []batchCheckReason `json:"reasons"`
}

type batchCheckReason struct {
	Code      string       `json:"code"`
	Schema    string       `json:"schema,omitempty"`
	Table     string       `json:"table,omitempty"`
	Column    string       `json:"column,omitempty"`
	ErrorCode errcode.Code `json:"error_code,omitempty"`
}

func (p printer) batchCheck(ctx context.Context, o options, name string) int {
	fail := func(code int, err error) int { return report(p.err, p.machine, code, err) }
	t, err := reporttemplate.Load(name)
	if err != nil {
		return fail(2, err)
	}
	requirements, err := t.Requirements()
	if err != nil {
		return fail(2, err)
	}
	cfg, err := config.LoadForImport()
	if err != nil {
		return fail(1, profileError(err))
	}
	plan, jobs, err := o.planBatch(cfg, t)
	if err != nil {
		return fail(2, err)
	}
	result := batchCheckResult{
		Report: t.Name, Requirements: len(requirements), Concurrency: plan.Concurrency, Timeout: plan.Timeout,
		Targets: make([]batchCheckItem, len(jobs)),
	}
	plan.eachTarget(ctx, o.timeout, func(child context.Context, i int) {
		item := &result.Targets[i]
		item.Status, item.Reasons = jobs[i].check(child, requirements)
		// Discard late answers, including drivers that ignored cancellation.
		if err := child.Err(); err != nil {
			item.Status, item.Reasons = unknownCheck("interrupted", err)
		}
	})
	for i, target := range plan.Targets {
		item := &result.Targets[i]
		item.Client, item.Profile, item.Production = target.Client, target.Profile, target.Production
		if target.Status == "cancelled" {
			item.Status = "unknown"
			item.Reasons = []batchCheckReason{{Code: "queued", ErrorCode: target.ErrorCode}}
		}
		switch item.Status {
		case "compatible":
			result.Compatible++
		case "incompatible":
			result.Incompatible++
		case "unknown":
			result.Unknown++
		}
	}
	if err := p.printBatchCheck(result); err != nil {
		return fail(1, errors.New("cannot write batch check result to stdout"))
	}
	if err := ctx.Err(); err != nil {
		return fail(1, err)
	}
	if result.Compatible != len(jobs) {
		return fail(1, fmt.Errorf("batch check found %d incompatible and %d unknown targets", result.Incompatible, result.Unknown))
	}
	p.audit.Result(result.Compatible, false)
	return 0
}

func (job batchJob) check(ctx context.Context, requirements []reporttemplate.Requirement) (string, []batchCheckReason) {
	pool, stage, err := job.open(ctx)
	if err != nil {
		return unknownCheck(stage, err)
	}
	defer pool.Close()
	if job.profile.SSH != nil {
		stop := context.AfterFunc(ctx, pool.Close)
		defer stop()
	}
	return checkRequirements(ctx, pool, requirements)
}

func (p printer) printBatchCheck(r batchCheckResult) error {
	if p.machine {
		return json.NewEncoder(p.out).Encode(r)
	}
	w := bufio.NewWriter(p.out)
	fmt.Fprintf(w, "%s · %d declared requirements · metadata only\n", r.Report, r.Requirements)
	for _, t := range r.Targets {
		label := batchTargetLabel(t.Client, t.Profile, t.Production)
		fmt.Fprintf(w, "%s · %s\n", label, t.Status)
		for _, reason := range t.Reasons {
			fmt.Fprintf(w, "  %s", reason.Code)
			for _, part := range []string{reason.Schema, reason.Table, reason.Column, string(reason.ErrorCode)} {
				if part != "" {
					fmt.Fprintf(w, " · %s", render.Cell(part))
				}
			}
			fmt.Fprintln(w)
		}
	}
	fmt.Fprintf(w, "%d compatible · %d incompatible · %d unknown\n", r.Compatible, r.Incompatible, r.Unknown)
	return w.Flush()
}
