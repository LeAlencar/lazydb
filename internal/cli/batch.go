package cli

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/errcode"
	"github.com/lealencar/lazydb/internal/export"
	"github.com/lealencar/lazydb/internal/reporttemplate"
	"github.com/spf13/pflag"
)

const (
	maxBatchConcurrency = 8
	maxBatchTargets     = 256
	maxBatchTimeout     = time.Hour
)

var batchReportCommand = command{"batch report", "(NAME | --preset NAME) --output-dir DIR", "Run a saved report separately for --clients A,B or repeated --target PROFILE. Use --dry-run to review"}
var errBatchUsage = errors.New("use batch report (NAME --output-format FORMAT | --preset NAME) with --clients A,B or --target PROFILE and --output-dir DIR, see lazydb help batch report --json")

type batchOptions struct {
	clients         string
	targets         []string
	concurrency     int
	allowProduction bool
	retry           string
}

func (b *batchOptions) flags(f *pflag.FlagSet) {
	f.StringVar(&b.clients, "clients", "", "Comma-separated client names for batch report or check, each with exactly one non-production profile")
	f.StringArrayVar(&b.targets, "target", nil, "Saved profile name or CLIENT/ALIAS for batch report or check (repeatable)")
	f.IntVar(&b.concurrency, "concurrency", 1, fmt.Sprintf("Concurrent batch targets (1–%d)", maxBatchConcurrency))
	f.BoolVar(&b.allowProduction, "allow-production", false, "Allow approved production profiles in mcp restrict or explicitly named production --target profiles in batch report or check")
	f.StringVar(&b.retry, "retry-failed", "", "Only run failed or cancelled selections from a previous batch report manifest")
}

func batchFlags(f *pflag.FlagSet) bool {
	return f.Changed("clients") || f.Changed("target") || f.Changed("concurrency") || f.Changed("allow-production") || f.Changed("retry-failed")
}

func (o options) validateBatch(f *pflag.FlagSet) error {
	check := f.Arg(1) == "check"
	var extra bool
	f.Visit(func(flag *pflag.Flag) {
		switch flag.Name {
		case "clients", "target", "concurrency", "allow-production", "timeout", "format", "json":
		case "retry-failed", "output-dir", "output-format", "mask", "param", "preset", "report-theme", "limit", "require-complete", "dry-run":
			extra = extra || check
		default:
			extra = true
		}
	})
	want := 3
	if f.Changed("preset") {
		want = 2
	}
	b := o.batch
	if extra || !check && f.Arg(1) != "report" || f.NArg() != want || f.Changed("clients") && b.clients == "" ||
		b.clients == "" && len(b.targets) == 0 || f.Changed("retry-failed") && (b.retry == "" || b.retry == "-") ||
		f.Changed("format") && o.format != "json" && (o.format != "table" || o.json) {
		return batchUsage(f)
	}
	if b.concurrency < 1 || b.concurrency > maxBatchConcurrency || o.timeout <= 0 || o.timeout > maxBatchTimeout {
		return fmt.Errorf("batch requires --concurrency 1–%d and a positive --timeout up to 1h", maxBatchConcurrency)
	}
	if check {
		return nil
	}
	if o.limit <= 0 {
		return errors.New("batch report requires a positive --limit when supplied")
	}
	return o.validateReportDirectory(f)
}

func batchGuide() any {
	return map[string]any{
		"command": "batch report", "read_only": true, "dry_run": "Offline selection, typed binding, formats and effective mask counts. No credentials, connections, audit or files.",
		"check":       "batch check NAME reads live metadata for reports/NAME.requirements.toml without running the report. Exit 1 for incompatible or unknown targets.",
		"targets":     "Use --clients A,B for single non-production profiles or repeat --target PROFILE or CLIENT/ALIAS. Production requires --target and --allow-production.",
		"max_targets": maxBatchTargets, "default_concurrency": 1, "max_concurrency": maxBatchConcurrency,
		"timeout": "Per target including connection setup, default 15s, maximum 1h.",
		"result":  "Ordered targets with status and receipt or error_code. Exit 1 with a receipt on stdout if any target fails or is cancelled.",
		"retry":   "Repeat the selection, report, parameters, masks and output options with --retry-failed MANIFEST. Only failed or cancelled targets run, in new directories.",
	}
}

func describeBatch(form *helpForm, add func(...string), schemas *schemaBuilder) {
	add("clients", "target", "concurrency", "allow-production", "timeout")
	form.Flags["concurrency"].Minimum, form.Flags["concurrency"].Maximum = new(1), new(maxBatchConcurrency)
	form.Flags["timeout"].Description = "Per-target deadline including connection setup, maximum 1h"
	form.AtLeastOne = []string{"clients", "target"}
	form.Constraints = []string{
		fmt.Sprintf("Select up to %d distinct profiles. --clients requires a single non-production profile per client. Production requires --target and --allow-production.", maxBatchTargets),
	}
	if form.Name == "batch check" {
		describeBatchCheck(form, schemas)
		return
	}
	add("retry-failed", "output-dir", "output-format", "param", "preset", "report-theme", "mask", "dry-run", "require-complete")
	form.Flags["output-dir"].Required = true
	form.Flags["output-format"].Enum = reportFormats
	form.Files = reportFormats
	form.Constraints = append(form.Constraints,
		"Supply a template name and distinct --output-format values or --preset NAME. Repeat --param once per required value. --mask adds to preset and profile masks.",
		"For HTML, --report-theme FILE overrides the preset theme. Either replaces individual client themes for every target.",
		"--dry-run checks local settings only. Live failures return exit 1 and keep successful receipts on stdout.",
		"--require-complete rejects truncated targets with export_incomplete. Repeat the flag and row limit on retries.",
		"Add --retry-failed MANIFEST to the original command to retry failed and cancelled targets only. No parameter values are saved.",
	)
	form.Result = schemas.of(batchResult{})
	if schemas.err == nil {
		fields := form.Result.Properties["targets"].Items.Properties
		fields["status"].Enum = []any{"planned", "skipped", "succeeded", "failed", "cancelled"}
		fields["stage"].Enum = []any{"queued", "profile", "connect", "directory", "export"}
	}
	form.Example = "lazydb batch report sales --clients north,south --param month=2026-01 --output-dir . --output-format csv --output-format html --dry-run --json"
}

// Only the public fields below cross the JSON boundary. In particular, keep
// credentials and selectors on the jobs, separate from their receipts.
type batchResult struct {
	DryRun          bool        `json:"dry_run"`
	Report          string      `json:"report"`
	Preset          string      `json:"preset,omitempty"`
	Formats         []string    `json:"formats"`
	Limit           int         `json:"limit"`
	RequireComplete bool        `json:"require_complete,omitempty"`
	ParameterCount  int         `json:"parameter_count"`
	Concurrency     int         `json:"concurrency"`
	Timeout         string      `json:"timeout"`
	Manifest        string      `json:"manifest,omitempty"`
	Succeeded       int         `json:"succeeded"`
	Failed          int         `json:"failed"`
	Targets         []batchItem `json:"targets"`
}

type batchItem struct {
	Client     string          `json:"client"`
	Profile    string          `json:"profile"`
	Production bool            `json:"production"`
	MaskCount  int             `json:"mask_count"`
	Status     string          `json:"status"`
	Stage      string          `json:"stage,omitempty"`
	ErrorCode  errcode.Code    `json:"error_code,omitempty"`
	Receipt    *export.Summary `json:"receipt,omitempty"`
}

type batchJob struct {
	profile config.Connection
	mask    export.Mask
	theme   *export.ReportTheme
}

// Finish resolving all identities and guards before opening any profile or
// creating a run directory. A qualified alias and its saved name are one job.
func (o options) planBatch(cfg *config.Config, t *reporttemplate.Template) (*batchResult, []batchJob, error) {
	if cfg.ValidateClients() != nil {
		return nil, nil, errcode.InvalidProfile.New("invalid client assignments or aliases, see lazydb config check")
	}
	b := o.batch
	var clients []string
	if b.clients != "" {
		clients = strings.Split(b.clients, ",")
	}
	if len(clients)+len(b.targets) > maxBatchTargets {
		return nil, nil, fmt.Errorf("choose at most %d batch targets", maxBatchTargets)
	}
	var names []string
	for i, name := range clients {
		idx := slices.IndexFunc(cfg.Clients, func(c config.Client) bool { return c.Name == name })
		if idx < 0 || len(cfg.Clients[idx].Profiles) != 1 {
			return nil, nil, fmt.Errorf("--clients entry %d needs exactly one saved profile, see lazydb clients --json or use --target", i+1)
		}
		names = append(names, cfg.Clients[idx].Profiles[0])
	}
	names = append(names, b.targets...)
	result := &batchResult{
		DryRun: o.dryRun, Report: t.Name, Preset: o.presetName, Formats: o.outputFormats, Limit: o.limit,
		RequireComplete: o.requireComplete,
		ParameterCount:  len(t.Parameters), Concurrency: b.concurrency, Timeout: o.timeout.String(),
	}
	jobs := make([]batchJob, len(names))
	seen := make(map[int]bool)
	for i, name := range names {
		// A missing saved reference in one client may happen to spell
		// another client's alias. Only explicit --target can use aliases.
		find := cfg.Find
		if i >= len(clients) {
			find = cfg.ResolveConnection
		}
		index, err := find(name)
		if err != nil || cfg.Connections[index].Validate() != nil {
			return nil, nil, errcode.InvalidProfile.New(fmt.Sprintf("batch target %d must match one valid saved profile, see lazydb clients --json", i+1))
		}
		if seen[index] {
			return nil, nil, fmt.Errorf("duplicate saved profile at batch target %d", i+1)
		}
		seen[index] = true
		c := cfg.Connections[index]
		if c.Production && (i < len(clients) || !b.allowProduction) {
			return nil, nil, fmt.Errorf("production target %d requires explicit --target and --allow-production", i+1)
		}
		mask := o.mask.WithRequired(c.RequiredReportMasks(t.Name))
		jobs[i] = batchJob{profile: c, mask: mask}
		result.Targets = append(result.Targets, batchItem{
			Client: cfg.ClientForProfile(c.Name), Profile: c.Name, Production: c.Production,
			MaskCount: mask.SelectorCount(), Status: "planned",
		})
	}
	if b.retry != "" {
		if err := result.filterRetry(b.retry, o.maskArgs); err != nil {
			return nil, nil, err
		}
	}
	return result, jobs, nil
}

func (p printer) batchReport(ctx context.Context, o options, name string, preset *reporttemplate.Preset) int {
	fail := func(code int, err error) int { return report(p.err, p.machine, code, err) }
	t, err := o.bindReport(name, preset)
	if err != nil {
		return fail(2, err)
	}
	// Duplicate config fields must not override production flags or targets.
	cfg, err := config.LoadForImport()
	if err != nil {
		return fail(1, profileError(err))
	}
	result, jobs, err := o.planBatch(cfg, t.Template)
	if err != nil {
		return fail(2, err)
	}
	// Validate each selected theme before opening any database or creating
	// a directory. A retry has no dependency on skipped clients' assets.
	for i, item := range result.Targets {
		if item.Status == "skipped" {
			continue
		}
		if err := ctx.Err(); err != nil {
			return fail(1, err)
		}
		jobs[i].theme, err = o.profileTheme(cfg, item.Profile)
		if err != nil {
			return fail(2, fmt.Errorf("batch target %d: %w", i+1, err))
		}
	}
	if !o.dryRun {
		err = p.executeBatch(ctx, o, t, result, jobs)
		if err != nil && result.Succeeded+result.Failed == 0 {
			return fail(1, err)
		}
		// Even an interrupted stdout write can follow successful targets.
		// Keep recovery advice off the canonical retry manifest.
		fail = func(code int, err error) int {
			return reportFor(p.err, p.machine, code, err, errcode.Batch)
		}
	}
	if writeErr := p.printBatch(result); writeErr != nil {
		return fail(1, errors.New("cannot write batch report result to stdout"))
	}
	if err != nil {
		return fail(1, err)
	}
	if result.Failed != 0 {
		if ctx.Err() != nil {
			return fail(1, ctx.Err())
		}
		return fail(1, fmt.Errorf("%d batch targets failed, review targets before using --retry-failed", result.Failed))
	}
	p.audit.Result(result.Succeeded, slices.ContainsFunc(result.Targets, func(item batchItem) bool {
		return item.Receipt != nil && item.Receipt.Truncated
	}))
	return 0
}
