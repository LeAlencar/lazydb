package tui

import (
	"fmt"
	"slices"

	"github.com/lealencar/lazydb/internal/rowdata"
)

// Keep a page of profilers independent of the grid's cursor. Source positions
// come from the immutable F7 layout, even for duplicate or empty names.
type sampleOverview struct {
	cursor, count, first int
	source               func(int) int
	page                 []sampleColumn
	detail               bool
	exportDialog         *dialog
}

type sampleColumn struct {
	index   int
	stats   *rowdata.ColumnProfiler // nil for masked fields
	summary rowdata.ColumnProfile
}

// The export draft owns its snapshot and masks. Even if a full read or all
// fields are selected, inspect only the currently loaded, visible fields.
func (m *Model) openExportOverview() {
	d, e := m.dialog, m.dialog.export
	o := &sampleOverview{
		count: len(e.visible), exportDialog: d,
		source: func(i int) int { return e.visible[i] },
	}
	if e.all {
		o.cursor = max(0, slices.Index(e.visible, d.offset))
	} else {
		o.cursor = d.offset
	}
	p := &columnProfile{source: "SQL results", overview: o}
	if e.page > 0 {
		p.source = fmt.Sprintf("Table page %d", e.page)
	}
	m.dialog = &dialog{data: d.data, profile: p}
}

func (m Model) overviewSize() (width, perPage int, compact bool) {
	width = max(30, min(m.width-2, 88)) - 4
	// At 32×12 two columns fit as pairs of lines. Wider layouts use a
	// shared heading and one line per column.
	compact = width < 52
	perPage = m.height - 9
	if compact {
		perPage = (m.height - 8) / 2
	}
	return width, max(1, min(10, perPage)), compact
}

func (m *Model) syncOverview() {
	d := m.dialog
	o := d.profile.overview
	if o.detail {
		c := &o.page[o.cursor-o.first]
		changed := c.summary.Rows != d.profile.rows
		if changed {
			c.summary = c.stats.Summary()
		}
		if changed || d.lines == nil {
			d.title = profileTitle(d.data, c.index)
			d.lines = profileLines(c.summary)
		}
		return
	}
	_, n, _ := m.overviewSize()
	first := o.cursor / n * n
	size := min(n, o.count-first)
	if first != o.first || size != len(o.page) {
		o.first, o.page = first, make([]sampleColumn, size)
		for i := range o.page {
			c := &o.page[i]
			c.index = o.source(first + i)
			if o.exportDialog == nil || !o.exportDialog.export.masked[c.index] {
				c.stats = rowdata.NewSampleProfiler(d.data, c.index)
			}
		}
	}
	for i := range o.page {
		c := &o.page[i]
		if c.stats != nil && c.summary.Rows != d.profile.rows {
			c.summary = c.stats.Summary()
		}
	}
}

func (m *Model) overviewKey(key string) {
	d := m.dialog
	o := d.profile.overview
	if key == "q" || key == "esc" && !o.detail {
		m.dialog = o.exportDialog
		return
	}
	if o.detail {
		switch key {
		case "esc", "backspace", "enter":
			o.detail, d.offset, d.lines = false, 0, nil
		default:
			m.scrollDialog(d, key)
		}
		return
	}
	_, n, _ := m.overviewSize()
	switch key {
	case "up", "k":
		o.cursor--
	case "down", "j":
		o.cursor++
	case "pgup":
		o.cursor -= n
	case "pgdown":
		o.cursor += n
	case "home", "g":
		o.cursor = 0
	case "end", "G":
		o.cursor = o.count - 1
	case "enter":
		o.detail = o.page[o.cursor-o.first].stats != nil
	}
	o.cursor = max(0, min(o.cursor, o.count-1))
}
