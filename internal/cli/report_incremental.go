package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/errcode"
	"github.com/lealencar/lazydb/internal/export"
	"github.com/lealencar/lazydb/internal/incremental"
	"github.com/lealencar/lazydb/internal/reporttemplate"
	"github.com/spf13/pflag"
)

var incrementalCommand = command{"report incremental", "NAME | --preset NAME", "Export [lower, upper) to a new --csv FILE on --conn PROFILE. Supply --upper each time and --lower on the first run"}
var errIncrementalUsage = errors.New("use --conn PROFILE report incremental (NAME | --preset NAME) [--lower VALUE] --upper VALUE --csv FILE, see lazydb help report incremental --json")

type windowOptions struct {
	lower, upper string
	reset        bool
}

func (w *windowOptions) flags(f *pflag.FlagSet) {
	f.StringVar(&w.lower, "lower", "", "Inclusive first bound for report incremental, omit to resume")
	f.StringVar(&w.upper, "upper", "", "Exclusive upper bound for report incremental")
	f.BoolVar(&w.reset, "reset", false, "Replace this incremental report checkpoint only after a complete new window with --lower and --yes")
}

func isIncremental(f *pflag.FlagSet) bool {
	return f.Arg(0) == "report" && f.Arg(1) == "incremental"
}

func (o options) validateIncremental(f *pflag.FlagSet) error {
	var extra bool
	f.Visit(func(flag *pflag.Flag) {
		switch flag.Name {
		case "conn", "csv", "param", "preset", "mask", "mask-suggested", "limit", "timeout", "json", "format", "dry-run", "lower", "upper", "reset", "yes":
		default:
			extra = true
		}
	})
	want := 3
	if f.Changed("preset") {
		want = 2
	}
	if extra || f.NArg() != want || o.name == "" || o.csvPath == "" || o.csvPath == "-" || strings.HasPrefix(o.csvPath, "--") ||
		!utf8.ValidString(o.csvPath) || strings.ContainsRune(o.csvPath, 0) || o.timeout <= 0 || o.limit <= 0 ||
		f.Changed("format") && o.format != "json" && (o.format != "table" || o.json) ||
		o.window.upper == "" || f.Changed("lower") && o.window.lower == "" {
		return errIncrementalUsage
	}
	if (f.Changed("reset") || f.Changed("yes")) && (!o.window.reset || !o.yes || o.window.lower == "") {
		return errors.New("a deliberate reset requires --reset --yes and --lower together")
	}
	return nil
}

func describeIncremental(form *helpForm, add func(...string), schemas *schemaBuilder) {
	add("conn", "csv", "param", "preset", "mask", "mask-suggested", "timeout", "dry-run", "lower", "upper", "reset", "yes")
	for _, flag := range []string{"conn", "csv", "upper"} {
		form.Flags[flag].Required = true
	}
	form.Flags["reset"].Requires = []string{"yes", "lower"}
	form.Flags["yes"].Requires = []string{"reset"}
	form.Flags["mask-suggested"].Description = "Mask all matching columns on export. A dry run records this choice without reading any rows."
	form.Files = []string{"csv"}
	form.Constraints = []string{
		"Use one saved SELECT or CSV-only preset with column >= {{lower:int}} AND column < {{upper:int}}. Matching int, date and month types are supported. Bind other values with --param.",
		"Pass --lower only for the first window or with --reset --yes. Resume from the private checkpoint for the profile, template and typed filters. Repeat masks. Truncation fails the whole export.",
		"--dry-run reads local settings and checkpoint only. Target resolution, SQL execution, mask matches and file availability are deferred.",
	}
	form.Result = &schema{OneOf: []*schema{schemas.of(incremental.Plan{}), schemas.of(export.Summary{})}}
	form.Example = "lazydb --conn reader report incremental orders --lower 100 --upper 104 --csv orders.csv --dry-run --json"
}

func (p printer) incrementalReport(ctx context.Context, o options, name string, preset *reporttemplate.Preset) int {
	fail := func(code int, err error) int { return report(p.err, p.machine, code, err) }
	var t *reporttemplate.Template
	var err error
	if preset != nil {
		t = preset.Template
	} else {
		t, err = reporttemplate.Load(name)
		if err != nil {
			return fail(2, err)
		}
	}
	window, err := t.Window(o.params, o.window.upper)
	if err != nil {
		return fail(2, err)
	}
	if o.window.lower != "" {
		if _, err := window.Args(o.window.lower); err != nil {
			return fail(2, err)
		}
	}
	cfg, err := config.Load()
	if err != nil {
		return fail(1, errcode.InvalidProfile.New("cannot load incremental report profiles"))
	}
	index, err := cfg.ResolveConnection(o.name)
	if err != nil || cfg.Connections[index].Validate() != nil {
		return fail(2, errcode.InvalidProfile.New("choose a valid saved incremental report profile"))
	}
	req := incremental.Request{
		Profile: cfg.Connections[index], Window: window, Lower: o.window.lower, Reset: o.window.reset,
		Mask: o.mask, Suggested: o.suggestions.accept, CSV: o.csvPath, Limit: o.limit,
	}
	p.audit.Target(req.Profile.Name, false)
	plan, result, err := req.Run(ctx, o.dryRun)
	if !o.dryRun {
		fail = p.exportError
	}
	if err != nil {
		if ctx.Err() != nil {
			return fail(1, ctx.Err())
		}
		if errors.Is(err, incremental.ErrInput) {
			return fail(2, err)
		}
		return fail(1, err)
	}
	if o.dryRun {
		if p.machine {
			err = json.NewEncoder(p.out).Encode(plan)
		} else {
			_, err = fmt.Fprintf(p.out, "Dry run · %s · %s %s · CSV · masks %d · suggested %t · limit %d (0 unlimited)\n", plan.Mode, plan.BoundType, plan.Interval, plan.MaskCount, plan.MaskSuggested, plan.Limit)
		}
		if err != nil {
			return fail(1, errors.New("cannot write incremental report plan"))
		}
		return 0
	}
	if err := p.receipt(result, ""); err != nil {
		return fail(1, errors.New("CSV published and checkpoint advanced, cannot write receipt"))
	}
	return 0
}
