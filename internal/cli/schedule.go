package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/schedule"
	"github.com/spf13/pflag"
)

var errScheduleUsage = errors.New("use schedule plan NAME [-f JOB.toml], schedule enable NAME -f JOB.toml, schedule list or schedule pause|resume|remove|run|receipts NAME with optional --json or --format table|json")

func scheduleGuide() any {
	return map[string]any{
		"plan":       "schedule plan NAME -f JOB.toml is offline. Use schedule enable with the same inputs to save it.",
		"definition": "Private TOML with profile, report and formats or preset, directory, daily (HH:MM), zone, optional timeout (1s to 1h, default 15s) and positive limit.",
		"runner":     "schedule run NAME checks once. No timer is installed. Only today's first occurrence after enable or resume is eligible. Missing minutes and prior dates are skipped.",
		"read_only":  true,
		"formats":    reportFormats,
	}
}

func describeSchedule(form *helpForm, add func(...string), schemas *schemaBuilder) {
	form.Example = "lazydb " + form.Name + " dispatch --json"
	switch form.Name {
	case "schedule plan", "schedule enable":
		add("file")
		form.Flags["file"].Required = form.Name == "schedule enable"
		form.Flags["file"].Description = "Private local TOML with profile, report and formats or preset, directory, daily, zone and optional timeout and limit"
		form.Example += " -f daily.toml"
		form.Constraints = []string{
			"Use an exact non-production saved profile with an environment variable, secret reference or absolute SQLite file. Supply all typed defaults in a preset.",
			"Use HH:MM, a named time zone, a private absolute output directory and a timeout from 1s to 1h (default 15s). Only enable saves state.",
		}
		if form.Name == "schedule plan" {
			form.Constraints = append(form.Constraints, "Omit --file to inspect a saved schedule.")
		}
		form.Result = schemas.of(schedule.Plan{})
	case "schedule list":
		form.Example = "lazydb schedule list --json"
		form.Result = object(properties{"schedules": schemas.of([]schedule.Status{})})
	case "schedule receipts":
		form.Result = object(properties{"receipts": schemas.of([]schedule.Receipt{})})
	case "schedule run":
		form.Constraints = []string{"Checks one schedule once. No attempts on paused, already attempted or missed days. No retries after failure."}
		form.Files = reportFormats
		form.Result = schemas.of(schedule.Receipt{})
	default:
		form.Result = schemas.of(schedule.Status{})
	}
}

func (o options) schedule(ctx context.Context, f *pflag.FlagSet, duplicate string, p printer) int {
	action, name := f.Arg(1), f.Arg(2)
	review := action == "plan" || action == "enable"
	invalid := duplicate != "" || action == "enable" && !f.Changed("file") ||
		f.Changed("file") && (!review || o.file == "" || strings.HasPrefix(o.file, "-"))
	f.Visit(func(flag *pflag.Flag) {
		switch flag.Name {
		case "json", "format", "file":
		default:
			invalid = true
		}
	})
	if invalid || f.Changed("format") && o.format != "json" && (o.format != "table" || o.json) ||
		action == "list" && f.NArg() != 2 || action != "list" && (f.NArg() != 3 || !config.ValidReportName(name)) {
		return report(p.err, p.machine, 2, errScheduleUsage)
	}
	if err := ctx.Err(); err != nil {
		return report(p.err, p.machine, 1, err)
	}
	now := time.Now()
	var result any
	var text strings.Builder
	switch action {
	case "plan", "enable":
		plan, err := schedule.Review(name, o.file, now, action == "enable")
		if err != nil {
			return report(p.err, p.machine, 2, err)
		}
		p.audit.Target(plan.Profile, false)
		result = plan
		fmt.Fprintf(&text, "%s · %s · daily %s %s\nProfile %s (%s) · report %s", name, plan.Status, plan.Daily, plan.Zone, render.Cell(plan.Profile), plan.Source, plan.Report)
		if plan.Preset != "" {
			fmt.Fprintf(&text, " · preset %s", plan.Preset)
		}
		fmt.Fprintf(&text, "\nMasks %d profile, %d preset · %d parameters · limit %d (0 unlimited) · timeout %s\nDirectory %s · %s\n",
			plan.ProfileMasks, plan.PresetMasks, plan.Parameters, plan.Limit, plan.Timeout, render.Cell(plan.Directory), strings.Join(plan.Formats, ", "))
		for _, t := range plan.NextRuns {
			fmt.Fprintln(&text, "Next", t.Format(time.RFC3339))
		}
	case "list":
		items, err := schedule.List()
		if err != nil {
			return report(p.err, p.machine, 1, err)
		}
		p.audit.Result(len(items), false)
		result = map[string]any{"schedules": items}
		if len(items) == 0 {
			text.WriteString("No local schedules.\n")
		}
		for _, s := range items {
			fmt.Fprintln(&text, s.Name, s.Status)
		}
	case "pause", "resume", "remove":
		s, err := schedule.Change(name, action, now)
		if err != nil {
			return report(p.err, p.machine, 1, err)
		}
		result = s
		fmt.Fprintln(&text, s.Name, s.Status)
	case "run":
		r, err := schedule.Run(ctx, name, now)
		if r.Profile != "" {
			p.audit.Target(r.Profile, false)
		}
		if err != nil {
			return report(p.err, p.machine, 1, err)
		}
		if r.RowCount != nil {
			p.audit.Result(*r.RowCount, r.Metadata.OutputTruncated)
		}
		result = r
		printAttempt(&text, r)
	case "receipts":
		items, err := schedule.Receipts(name)
		if err != nil {
			return report(p.err, p.machine, 1, err)
		}
		p.audit.Result(len(items), false)
		result = map[string]any{"receipts": items}
		if len(items) == 0 {
			text.WriteString("No attempts.\n")
		}
		for _, r := range items {
			printAttempt(&text, r)
		}
	default:
		return report(p.err, p.machine, 2, errScheduleUsage)
	}
	if p.machine {
		return output(p.out, p.err, result)
	}
	if _, err := io.WriteString(p.out, text.String()); err != nil {
		return report(p.err, false, 1, errors.New("cannot write schedule result"))
	}
	return 0
}

func printAttempt(w io.Writer, r schedule.Receipt) {
	fmt.Fprint(w, r.Name, " ", r.Status)
	if r.ScheduledAt != nil {
		fmt.Fprint(w, " · ", r.ScheduledAt.Format(time.RFC3339))
	}
	if r.RowCount != nil && r.Metadata != nil {
		fmt.Fprintf(w, " · %d rows · %s · masked columns %v", *r.RowCount, r.Metadata.Completeness, r.Metadata.MaskedColumns)
	}
	fmt.Fprintln(w)
}
