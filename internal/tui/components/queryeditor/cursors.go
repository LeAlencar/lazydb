package queryeditor

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/lealencar/lazydb/internal/render"
	"github.com/rivo/uniseg"
)

// Ranges stay in source order, even when the search wraps. The most recent
// match immediately precedes the primary in circular order. Publish a fresh
// set on every change so the listing cache and pending pastes can identify it.
type cursorSet struct {
	ranges  []render.SQLRange
	primary int
	whole   bool
}

func (key listingKey) ranges() []render.SQLRange {
	if key.cursors == nil {
		return nil
	}
	return key.cursors.ranges
}

func (c *cursorSet) selecting() bool { return c.ranges[0].Start != c.ranges[0].End }

func (c *cursorSet) latest() render.SQLRange {
	if c.primary == 0 {
		return c.ranges[len(c.ranges)-1]
	}
	return c.ranges[c.primary-1]
}

func (m Model) MultiCursor() bool { return m.cursors != nil }

func (m Model) CanSelectNext() bool {
	return !m.browsing && (m.cursors == nil || m.cursors.selecting())
}

func (m *Model) ClearCursors() {
	m.cursors = nil
	m.notice = ""
}

func identifierRune(r rune) bool {
	return r == '_' || r == '$' || unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsMark(r)
}

func identifierRange(sql string, at int) render.SQLRange {
	lo, hi := at, at
	for lo > 0 {
		r, n := utf8.DecodeLastRuneInString(sql[:lo])
		if !identifierRune(r) {
			break
		}
		lo -= n
	}
	for hi < len(sql) {
		r, n := utf8.DecodeRuneInString(sql[hi:])
		if !identifierRune(r) {
			break
		}
		hi += n
	}
	return render.SQLRange{Start: lo, End: hi}
}

// Cluster boundaries depend on surrounding text (e.g. a run of regional
// indicators). Check the source as a whole, never just a potential match.
func clusterBoundaries(sql string) []bool {
	boundary := make([]bool, len(sql)+1)
	boundary[0] = true
	for g := uniseg.NewGraphemes(sql); g.Next(); {
		_, end := g.Positions()
		boundary[end] = true
	}
	return boundary
}

// SelectNextOccurrence uses an explicit selection verbatim or matches the
// complete name around the caret. Nothing changes until a second match exists.
func (m *Model) SelectNextOccurrence() {
	if m.browsing || !m.focused {
		return
	}
	m.DismissCompletion()
	sql := m.SQL()
	c := m.cursors
	if c == nil {
		e := m.snapshotEdit(sql)
		seed := render.SQLRange{Start: e.lo, End: e.hi}
		if e.lo == e.hi {
			seed = identifierRange(sql, e.caret)
		}
		c = &cursorSet{ranges: []render.SQLRange{seed}, whole: e.lo == e.hi}
	} else if !m.CanSelectNext() {
		m.notice = "Press Esc before selecting another name."
		return
	}

	seed := c.ranges[c.primary]
	boundary := clusterBoundaries(sql)
	if seed.Start == seed.End || !boundary[seed.Start] || !boundary[seed.End] {
		m.notice = "Select text or place the cursor on an identifier."
		return
	}
	needle := sql[seed.Start:seed.End]
	find := func(from, to int) int {
		for from < to {
			i := strings.Index(sql[from:to], needle)
			if i < 0 {
				break
			}
			start := from + i
			end := start + len(needle)
			left, _ := utf8.DecodeLastRuneInString(sql[:start])
			right, _ := utf8.DecodeRuneInString(sql[end:])
			if boundary[start] && boundary[end] && (!c.whole || !identifierRune(left) && !identifierRune(right)) {
				return start
			}
			from = start + 1
		}
		return -1
	}

	// Search only the gap that hasn't been visited. Both ends exclude
	// partial overlaps, including those across the wrap point.
	start := -1
	if c.primary == 0 {
		start = find(c.latest().End, len(sql))
		if start < 0 {
			start = find(0, seed.Start)
		}
	} else {
		start = find(c.latest().End, seed.Start)
	}
	if start < 0 {
		m.notice = "No more occurrences."
		return
	}
	next := *c
	match := render.SQLRange{Start: start, End: start + len(needle)}
	next.ranges = slices.Clone(c.ranges)
	if start < seed.Start {
		next.ranges = slices.Insert(next.ranges, c.primary, match)
		next.primary++
	} else {
		next.ranges = append(next.ranges, match)
	}
	m.scopes = nil
	m.cursors, m.notice = &next, ""
}
