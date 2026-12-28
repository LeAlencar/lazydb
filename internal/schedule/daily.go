// Package schedule plans and runs daily saved reports on explicit local invocation.
package schedule

import (
	"errors"
	"time"
	_ "time/tzdata" // Also allow IANA zones on hosts without a zoneinfo database.
)

type daily struct {
	zone         *time.Location
	hour, minute int
}

func (d Definition) clock() (daily, error) {
	wall, err := time.Parse("15:04", d.Daily)
	if err != nil || wall.Format("15:04") != d.Daily {
		return daily{}, errors.New("use daily = \"HH:MM\" in 24-hour time")
	}
	zone, err := time.LoadLocation(d.Zone)
	if err != nil || d.Zone == "" || d.Zone == "Local" {
		return daily{}, errors.New("choose UTC or a named time zone such as America/Sao_Paulo")
	}
	return daily{zone, wall.Hour(), wall.Minute()}, nil
}

// Search offset intervals in chronological order. time.Date in the target
// zone can silently normalize gaps or choose either side of a fold. Here a
// missing minute has no occurrence and only the first repeated minute wins.
func (d daily) occurrence(date time.Time) time.Time {
	y, m, day := date.Date()
	wall := time.Date(y, m, day, d.hour, d.minute, 0, 0, time.UTC)
	for start := wall.Add(-24 * time.Hour).In(d.zone); start.Before(wall.Add(24 * time.Hour)); {
		_, offset := start.Zone()
		_, end := start.ZoneBounds()
		t := wall.Add(-time.Duration(offset) * time.Second)
		if !t.Before(start) && (end.IsZero() || t.Before(end)) {
			return t.In(d.zone)
		}
		if end.IsZero() || !end.After(start) {
			break
		}
		start = end
	}
	return time.Time{}
}

func (d daily) next(now time.Time) []time.Time {
	y, m, day := now.In(d.zone).Date()
	// Advance civil dates, even when a local midnight does not exist.
	date := time.Date(y, m, day, 0, 0, 0, 0, time.UTC)
	var runs []time.Time
	for len(runs) < 3 {
		if t := d.occurrence(date); t.After(now) {
			runs = append(runs, t)
		}
		date = date.AddDate(0, 0, 1)
	}
	return runs
}
