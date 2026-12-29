package schedule

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// A nil field is an unrestricted "*". Retain this distinction for cron's
// day-of-month and day-of-week rule.
type field []bool

func (f field) contains(n int) bool { return f == nil || f[n] }

func (c *calendar) parseCron(expr string) error {
	parts := strings.Fields(expr)
	if len(parts) != 5 || strings.Trim(expr, "0123456789*,-/ ") != "" {
		return errors.New(`use five numeric cron fields (minute hour day month weekday), for example "0 9 * * 1-5"`)
	}
	var minutes, hours field
	for i, spec := range []struct {
		dest     *field
		name     string
		min, max int
	}{
		{&minutes, "minute", 0, 59}, {&hours, "hour", 0, 23},
		{&c.days, "day", 1, 31}, {&c.months, "month", 1, 12}, {&c.weekdays, "weekday", 0, 7},
	} {
		values, ok := parseField(parts[i], spec.min, spec.max)
		if !ok {
			return fmt.Errorf("use cron %s values %d-%d, lists, ascending ranges, * or positive steps on ranges or *", spec.name, spec.min, spec.max)
		}
		*spec.dest = values
	}
	if c.weekdays != nil && c.weekdays[7] {
		c.weekdays[0] = true
	}
	for m := range 24 * 60 {
		if hours.contains(m/60) && minutes.contains(m%60) {
			c.minutes = append(c.minutes, m)
		}
	}
	// Check the expanded times, including the wrap at midnight. Lists,
	// ranges and steps can combine to be more frequent than any one term.
	last := c.minutes[len(c.minutes)-1] - 24*60
	for _, m := range c.minutes {
		if m-last < 5 {
			return errors.New(`space cron times at least 5 minutes apart on the 24-hour clock, for example "*/5 * * * *"`)
		}
		last = m
	}
	return nil
}

func parseField(s string, min, max int) (field, bool) {
	if s == "*" {
		return nil, true
	}
	values := make(field, max+1)
	for term := range strings.SplitSeq(s, ",") {
		base, stride, stepped := strings.Cut(term, "/")
		lo, hi, step := min, max, 1
		if base != "*" {
			left, right, ranged := strings.Cut(base, "-")
			var ok bool
			lo, ok = number(left, min, max)
			if !ok || stepped && !ranged {
				return nil, false
			}
			hi = lo
			if ranged {
				hi, ok = number(right, lo, max)
				if !ok {
					return nil, false
				}
			}
		}
		if stepped {
			var ok bool
			step, ok = number(stride, 1, hi-lo+1)
			if !ok {
				return nil, false
			}
		}
		for v := lo; v <= hi; v += step {
			values[v] = true
		}
	}
	return values, true
}

func number(s string, min, max int) (int, bool) {
	if len(s) == 0 || len(s) > 2 || s[0] < '0' || s[0] > '9' {
		return 0, false
	}
	v, err := strconv.Atoi(s)
	return v, err == nil && v >= min && v <= max
}
