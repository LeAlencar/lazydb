package tui

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/rowdata"
	"github.com/lealencar/lazydb/internal/tui/components"
)

type columnProfile struct {
	stats                       *rowdata.ColumnProfiler
	source                      string
	rows                        int
	partial, truncated, limited bool
}

func (m *Model) openColumnProfile() {
	g := m.columnGrid()
	if g == nil || g.Detail() {
		return
	}
	_, col := g.Cursor()
	p := &columnProfile{stats: rowdata.NewColumnProfiler(g.Data, col), source: "SQL results"}
	if m.activePanel == panelMain {
		p.source = fmt.Sprintf("Table page %d", m.tableview.CurrentPage()+1)
	}
	// Put the source index before the label, even on a very narrow screen.
	label := render.Cell(fmt.Sprintf("%.128s", g.Data.Columns[col]))
	m.drag = noDivider
	m.dialog = &dialog{
		title: fmt.Sprintf("Column profile #%d  %s", col+1, label),
		data:  g.Data, profile: p,
	}
}

// Appends preserve the grid and its selection. Discard the profile if a
// cancellation, error or replacement invalidates its source instead.
func (m *Model) syncColumnProfile() {
	d, g := m.dialog, m.columnGrid()
	if g == nil || g.Data != d.data {
		m.dialog = nil
		return
	}
	p := d.profile
	p.partial = g.Partial
	p.limited = len(g.Data.Rows) > rowdata.MaxProfileRows
	p.truncated = p.limited || g.Data.Truncated
	if d.lines == nil || p.rows != min(len(g.Data.Rows), rowdata.MaxProfileRows) {
		s := p.stats.Summary()
		p.rows, d.lines = s.Rows, profileLines(s)
	}
}

// Keep scope and completeness visible when scrolling through long numbers.
func (p *columnProfile) header(width int) []string {
	var flags []string
	if p.partial {
		flags = append(flags, "partial")
	}
	if p.truncated {
		flags = append(flags, "truncated")
	}
	status := strings.Join(flags, " ")
	source := ansi.Truncate(p.source, width-len(status)-2, "…")
	sample := db.RowCountLabel(p.rows) + " loaded"
	if p.limited {
		sample = "first " + db.RowCountLabel(p.rows)
	}
	return []string{components.Across(width, source, components.Title(status)), components.Across(width, "Sample", sample)}
}

func profileLines(s rowdata.ColumnProfile) []string {
	lines := []string{
		fmt.Sprintf("NULL     %-4d Empty   %d", s.Nulls, s.Empty),
		fmt.Sprintf("Distinct %-4d Binary  %d", s.Distinct, s.Binary),
		fmt.Sprintf("Numeric  %-4d Text    %d", s.Numeric, s.Invalid),
	}
	if s.Rows == 0 {
		return append(lines, "No rows loaded")
	}
	if s.Numeric > 0 {
		lines = append(lines, "", "Min      "+s.Min, "Max      "+s.Max, "Sum      "+s.Sum, "Mean     "+s.Mean)
	}
	if s.Distinct == 0 {
		return append(lines, "No text values")
	}
	lines = append(lines, "", components.Title("Distribution"), "Count  Value (first seen)")
	for _, b := range s.Distribution.Values {
		lines = append(lines, fmt.Sprintf("%5d  %s", b.Count, strconv.Quote(b.Value)))
	}
	if n := s.Distribution.OtherCount; n > 0 {
		lines = append(lines, fmt.Sprintf("%5d  Other", n))
	}
	return lines
}
