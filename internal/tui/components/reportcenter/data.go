// Package reportcenter browses local metadata for the active profile.
// A selection can request a new template review, never an execution.
package reportcenter

import (
	"context"
	"fmt"
	"strings"
	"time"

	"golang.org/x/text/unicode/norm"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/export"
	"github.com/lealencar/lazydb/internal/receipts"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/reporttemplate"
	"github.com/lealencar/lazydb/internal/schedule"
)

const (
	templates = iota
	history
	schedules
	sections
)

// Scope captures names only. An empty label reserves a template assigned
// exclusively to other clients. Unassigned templates remain shared.
type Scope struct {
	profile string
	demo    bool
	labels  map[string]string
}

func NewScope(profile, client string, demo bool, groups []config.Client) Scope {
	s := Scope{profile, demo, make(map[string]string)}
	for _, group := range groups {
		for _, ref := range group.Reports {
			if group.Name == client {
				s.labels[ref.Name] = render.Cell(ref.DisplayName())
			} else if _, ok := s.labels[ref.Name]; !ok {
				s.labels[ref.Name] = ""
			}
		}
	}
	return s
}

func (s Scope) label(name string) string {
	if name == "" {
		return "Ad hoc"
	}
	if label, assigned := s.labels[name]; assigned {
		return label
	}
	return name
}

type Item struct {
	Report                      string
	Receipt                     *receipts.Entry
	CanReview                   bool
	key, title, summary, search string
	details                     []string
}

type section struct {
	items []Item
	empty string
}

type Snapshot [sections]section

func fold(text string) string {
	return strings.ToLower(norm.NFC.String(text))
}

func (s *section) add(i Item) {
	i.search = fold(strings.Join([]string{i.title, i.Report, i.summary, i.search}, " "))
	s.items = append(s.items, i)
}

type outcome struct {
	when    time.Time
	summary string
	details []string
}

func result(rows int, meta export.Metadata) outcome {
	count := fmt.Sprintf("%d rows", rows)
	if rows == 1 {
		count = "1 row"
	}
	summary := count + " · " + meta.Completeness
	masks := "Masks  none"
	if len(meta.MaskedColumns) != 0 {
		masks = fmt.Sprintf("Masks  %v", meta.MaskedColumns)
	}
	return outcome{summary: summary, details: []string{summary, masks}}
}

func stamp(t time.Time) string {
	return t.UTC().Format("2006-01-02 15:04 UTC")
}

// Load runs in a tab-owned worker. The three sources fail independently.
// Build the latest outcome index once, before any filtering or rendering.
func (s Scope) Load(ctx context.Context) Snapshot {
	var data Snapshot
	if ctx.Err() != nil {
		return data
	}
	names, err := reporttemplate.List()
	data[templates].empty = "No saved templates\nAdd a report SQL file"
	if err != nil {
		data[templates].empty = "Templates unavailable\nCtrl+R to retry"
	}
	available := make(map[string]bool, len(names))
	for _, name := range names {
		available[name] = s.label(name) != ""
	}
	latest := map[string]outcome{}
	data[history] = s.readHistory(ctx, available, latest)
	data[schedules] = s.readSchedules(ctx, available, latest)
	for _, name := range names {
		if !available[name] {
			continue
		}
		r, ok := latest[name]
		if !ok {
			r.summary = "No recent outcome"
			r.details = []string{r.summary}
		}
		data[templates].add(Item{key: name, title: s.label(name), Report: name,
			CanReview: true, summary: r.summary, details: r.details})
	}
	return data
}

func (s Scope) readHistory(ctx context.Context, available map[string]bool, latest map[string]outcome) section {
	var list section
	entries, err := receipts.ForTarget(ctx, s.profile, s.demo)
	switch {
	case err != nil:
		list.empty = "History unavailable\nCtrl+R to retry"
	case s.profile == "" && !s.demo:
		list.empty = "No profile for history\nUse a saved profile or demo"
	case s.profile != "" && !config.ValidPublicName(s.profile):
		list.empty = "Profile withheld in history"
	default:
		list.empty = "No retained receipts\nCLI flag  --keep-receipts N"
	}
	for i := range entries {
		e := &entries[i]
		label := s.label(e.Report)
		if label == "" {
			continue
		}
		var formats []string
		for _, file := range e.Files {
			formats = append(formats, strings.ToUpper(file.Format))
		}
		id := fmt.Sprintf("#%d", e.ID)
		r := result(e.RowCount, e.Metadata)
		r.when = e.Time
		formatsText := strings.Join(formats, " ")
		origin := strings.ToUpper(e.Source) + " · " + e.Metadata.Scope + " · " + e.Verification
		r.details = append(r.details, "Receipt "+id+"  "+formatsText, stamp(e.Time), origin)
		list.add(Item{key: id, title: id + "  " + label, Report: e.Report, Receipt: e, search: formatsText + " " + origin,
			CanReview: e.HasPaths() && available[e.Report], summary: r.summary, details: r.details})
		if e.Report != "" && r.when.After(latest[e.Report].when) {
			latest[e.Report] = r
		}
	}
	return list
}

func (s Scope) readSchedules(ctx context.Context, available map[string]bool, latest map[string]outcome) section {
	var list section
	jobs, err := schedule.ForProfile(ctx, s.profile)
	switch {
	case err != nil:
		list.empty = "Schedules unavailable\nCtrl+R to retry"
	case s.profile == "":
		list.empty = "Schedules need a profile\nOpen a saved profile"
	default:
		list.empty = "No saved schedules\nTry lazydb schedule plan"
	}
	for _, job := range jobs {
		label := s.label(job.Report)
		if label == "" {
			continue
		}
		if job.Preset != "" {
			label = "Preset " + job.Preset
		}
		status := "No attempts yet"
		var r outcome
		if a := job.Latest; a != nil {
			status = a.Status
			if a.Status == "success" {
				r = result(*a.RowCount, *a.Metadata)
			}
			r.when = *a.StartedAt
			r.details = append(r.details, stamp(r.when))
			if job.Report != "" && r.when.After(latest[job.Report].when) {
				source := job.Name + " · " + status
				latest[job.Report] = outcome{r.when, source, append([]string{source}, r.details...)}
			}
		}
		summary := job.Status + " · " + status
		details := append([]string{summary}, r.details...)
		details = append(details, job.Daily+" "+render.Cell(job.Zone))
		list.add(Item{key: job.Name, title: job.Name + "  " + label, Report: job.Report,
			CanReview: available[job.Report], summary: summary, details: details})
	}
	return list
}
