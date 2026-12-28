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
	overview                    *sampleOverview
	projection                  *render.Projection
	source                      string
	rows                        int
	partial, truncated, limited bool
}

func (m *Model) openColumnProfile(overview bool) {
	g := m.columnGrid()
	if g == nil || g.Detail() || g.ColumnCount() == 0 {
		return
	}
	_, col := g.Cursor()
	pos := g.ColumnPosition(col)
	if !overview && pos < 0 {
		return
	}
	p := &columnProfile{source: "SQL results", projection: g.Projection()}
	if m.activePanel == panelMain {
		p.source = fmt.Sprintf("Table page %d", m.tableview.CurrentPage()+1)
	}
	m.drag = noDivider
	m.dialog = &dialog{data: g.Data, profile: p}
	if overview {
		p.overview = &sampleOverview{cursor: max(0, pos), count: g.ColumnCount(), source: g.Grid.SourceColumn}
	} else {
		p.stats = rowdata.NewColumnProfiler(g.Data, col)
		m.dialog.title = profileTitle(g.Data, col)
	}
}

func profileTitle(data *db.QueryResult, col int) string {
	// Put the source index before the label, even on a very narrow screen.
	return fmt.Sprintf("Column profile #%d  %s", col+1, render.Cell(fmt.Sprintf("%.128s", data.Columns[col])))
}

// Appends preserve the grid and its selection. Discard the profile if a
// cancellation, error or replacement invalidates its source instead.
func (m *Model) syncColumnProfile() {
	d := m.dialog
	p := d.profile
	if p.overview == nil || p.overview.exportDialog == nil {
		g := m.columnGrid()
		if g == nil || g.Data != d.data || g.Projection() != p.projection {
			m.dialog = nil
			return
		}
		p.partial = g.Partial
	}
	p.limited = len(d.data.Rows) > rowdata.MaxProfileRows
	p.truncated = p.limited || d.data.Truncated
	rows := min(len(d.data.Rows), rowdata.MaxProfileRows)
	if p.overview != nil {
		p.rows = rows
		m.syncOverview()
	} else if d.lines == nil || p.rows != rows {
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
		fmt.Sprintf("Distinct %-4s Binary  %d", distinctLabel(s), s.Binary),
		fmt.Sprintf("Numeric  %-4d Text    %d", s.Numeric, s.Invalid),
	}
	if s.Rows == 0 {
		return append(lines, "No rows loaded")
	}
	if s.DistinctLimited {
		lines = append(lines, "Distinct over 1 MiB limit")
	}
	if s.Numeric > 0 {
		lines = append(lines, "", "Min      "+s.Min, "Max      "+s.Max, "Sum      "+s.Sum, "Mean     "+s.Mean)
		lines = append(lines, histogramLines(s.Histogram)...)
	}
	if s.Distinct == 0 && !s.DistinctLimited {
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
