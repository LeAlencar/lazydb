package tableview

import (
	"fmt"
	"slices"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/theme"
	"github.com/lealencar/lazydb/internal/tui/components"
)

// Prefer the relationship under the horizontal cursor. A composite key
// always travels as a whole, with raw values in catalog order.
func (m Model) Relation() (db.ForeignKey, []string) {
	g, keys := m.Record()
	if g.Data == nil || len(g.Data.Rows) == 0 || len(keys) == 0 || len(g.Data.Columns) == 0 {
		return db.ForeignKey{}, nil
	}
	row, col := g.Cursor()
	key := keys[0]
	for _, k := range keys {
		if slices.Contains(k.Columns, g.Data.Columns[col]) {
			key = k
			break
		}
	}
	var values []string
	for _, source := range key.Columns {
		c := slices.Index(g.Data.Columns, source)
		if c < 0 || g.Data.IsNull(row, c) {
			return key, nil
		}
		values = append(values, g.Data.Rows[row][c])
	}
	return key, values
}

func (m *Model) SetRelated(data *db.QueryResult) { m.related = data }

func (m Model) RelatedHeight(h int) int {
	if len(m.keys) == 0 {
		return 0
	}
	return min(7, h/2)
}

func (m Model) Inspector(w, h int) string {
	t := theme.Active
	g, _ := m.Record()
	if g.Data == nil || len(g.Data.Rows) == 0 {
		return ""
	}
	row, col := g.Cursor()
	count := m.totalRows
	if count == 0 || m.filter != "" {
		count = m.currentPage*PageSize + len(g.Data.Rows)
	}
	position := fmt.Sprintf("%d/%d", m.currentPage*PageSize+row+1, count)
	lines := []string{components.Bar(w, components.Muted("RECORD"), components.Muted(position))}
	rh := m.RelatedHeight(h)
	end := h - rh
	if end > len(g.Data.Columns)+1 {
		lines = append(lines, "")
	}
	n := max(1, end-len(lines))
	start := max(0, min(col-n/2, len(g.Data.Columns)-n))
	key, values := m.Relation()
	for i := start; i < min(start+n, len(g.Data.Columns)); i++ {
		column := g.Data.Columns[i]
		value := g.Field(row, i)
		if slices.Contains(key.Columns, column) {
			value += theme.Symbol(" ↗", " >")
		}
		value = ansi.Truncate(value, max(3, w-ansi.StringWidth(column)-3, w/2-1), "…")
		label := ansi.Truncate(render.Cell(column), max(1, w-ansi.StringWidth(value)-3), "…")
		style := lipgloss.NewStyle()
		if i == col {
			style = style.Foreground(t.Primary).Bold(theme.Bold)
		}
		if g.Data.IsNull(row, i) {
			style = style.Foreground(t.Muted).Italic(theme.Italic)
		}
		lines = append(lines, " "+components.Muted(label)+strings.Repeat(" ", max(1, w-2-ansi.StringWidth(label+value)))+style.Render(value))
	}
	if rh > 0 {
		for len(lines) < end {
			lines = append(lines, "")
		}
		lines = append(lines, components.Bar(w, components.Muted("RELATED"), ""))
		if rh >= 6 {
			lines = append(lines, "")
		}
		name := key.Table
		if key.Schema != m.schema {
			name = key.Schema + "." + name
		}
		lines = append(lines, " "+components.Title(theme.Symbol("↳ ", "> ")+render.Cell(name)))
		if data := m.related; data != nil && len(data.Rows) > 0 {
			preview := render.NewGrid(data)
			for i, c := range data.Columns {
				if len(lines) >= h-1 {
					break
				}
				if !slices.Contains(key.References, c) {
					lines = append(lines, "   "+preview.Field(0, i))
				}
			}
		} else if values != nil {
			for i, name := range key.References {
				if i >= len(values) {
					break
				}
				lines = append(lines, " "+components.Muted(render.Cell(name))+" "+render.Cell(values[i]))
			}
		} else {
			lines = append(lines, " "+components.Muted("NULL"))
		}
	}
	return components.Surface(w, h, t.Sidebar, strings.Join(lines, "\n"))
}
