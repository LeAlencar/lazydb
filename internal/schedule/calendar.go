// Package schedule plans and runs saved reports on explicit local invocation.
package schedule

import (
	"errors"
	"strings"
	"time"
	_ "time/tzdata" // Also allow IANA zones on hosts without a zoneinfo database.
)

var errCalendar = errors.New("set exactly one of daily, weekly, monthly or cron to a nonempty string")

type calendar struct {
	zone                   *time.Location
	minutes                []int // Sorted local minutes since midnight.
	months, days, weekdays field
}

func (d Definition) clock() (calendar, error) {
	var c calendar
	count := 0
	for _, value := range []string{d.Daily, d.Weekly, d.Monthly, d.Cron} {
		if value != "" {
			count++
		}
	}
	if count != 1 {
		return c, errCalendar
	}
	zone, err := time.LoadLocation(d.Zone)
	if err != nil || d.Zone == "" || d.Zone == "Local" {
		return c, errors.New("choose UTC or a named time zone such as America/Sao_Paulo")
	}
	c.zone = zone
	if d.Cron != "" {
		err := c.parseCron(d.Cron)
		return c, err
	}
	at := d.Daily
	if d.Weekly != "" {
		day, wall, _ := strings.Cut(d.Weekly, " ")
		for wd := time.Sunday; wd <= time.Saturday; wd++ {
			if strings.EqualFold(day, wd.String()[:3]) || strings.EqualFold(day, wd.String()) {
				c.weekdays = make(field, 7)
				c.weekdays[wd] = true
				break
			}
		}
		if c.weekdays == nil {
			return c, errors.New(`use weekly = "Mon 08:30" with an English weekday`)
		}
		at = wall
	}
	if d.Monthly != "" {
		day, wall, _ := strings.Cut(d.Monthly, " ")
		n, ok := number(day, 1, 31)
		if !ok {
			return c, errors.New(`use monthly = "1 08:30" with a day from 1 to 31`)
		}
		c.days = make(field, 32)
		c.days[n] = true
		at = wall
	}
	wall, err := time.Parse("15:04", at)
	if err != nil || wall.Format("15:04") != at {
		return c, errors.New("use HH:MM in 24-hour time, for example 08:30")
	}
	c.minutes = []int{wall.Hour()*60 + wall.Minute()}
	return c, nil
}

func (c calendar) matches(date time.Time) bool {
	if !c.months.contains(int(date.Month())) {
		return false
	}
	day := c.days.contains(date.Day())
	weekday := c.weekdays.contains(int(date.Weekday()))
	if c.days != nil && c.weekdays != nil {
		// Cron accepts either match when both day fields are restricted.
		return day || weekday
	}
	return day && weekday
}

// Use UTC midnight as a civil date, even when local midnight does not exist.
func (c calendar) date(now time.Time) time.Time {
	y, m, day := now.In(c.zone).Date()
	return time.Date(y, m, day, 0, 0, 0, 0, time.UTC)
}

// Search offset intervals in chronological order. time.Date in the target
// zone can silently normalize gaps or choose either side of a fold. Here a
// missing minute has no occurrence and only the first repeated minute wins.
func (c calendar) occurrence(date time.Time, minute int) time.Time {
	wall := date.Add(time.Duration(minute) * time.Minute)
	for start := wall.Add(-24 * time.Hour).In(c.zone); start.Before(wall.Add(24 * time.Hour)); {
		_, offset := start.Zone()
		_, end := start.ZoneBounds()
		t := wall.Add(-time.Duration(offset) * time.Second)
		if !t.Before(start) && (end.IsZero() || t.Before(end)) {
			return t.In(c.zone)
		}
		if end.IsZero() || !end.After(start) {
			break
		}
		start = end
	}
	return time.Time{}
}

// A later occurrence or the end of the local day closes the polling window.
// Compare actual instants even during a repeated hour.
func (c calendar) due(now time.Time) time.Time {
	date := c.date(now)
	if c.matches(date) {
		for i := len(c.minutes) - 1; i >= 0; i-- {
			t := c.occurrence(date, c.minutes[i])
			if !t.IsZero() && !t.After(now) {
				return t
			}
		}
	}
	return time.Time{}
}

func (c calendar) next(now time.Time) []time.Time {
	// Bound impossible dates such as February 31. Twenty years includes
	// three leap days even across a non-leap century.
	date := c.date(now)
	end := date.AddDate(20, 0, 0)
	var runs []time.Time
	for ; date.Before(end); date = date.AddDate(0, 0, 1) {
		if !c.matches(date) {
			continue
		}
		for _, minute := range c.minutes {
			if t := c.occurrence(date, minute); t.After(now) {
				runs = append(runs, t)
				if len(runs) == 3 {
					return runs
				}
			}
		}
	}
	return runs
}
