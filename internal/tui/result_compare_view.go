package tui

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/rowdata"
	"github.com/lealencar/lazydb/internal/theme"
	"github.com/lealencar/lazydb/internal/tui/components"
)

func (p *resultComparison) view(w, h int) string {
	if p.drafts != nil && p.step != pickKeys {
		return p.draftView(w, h)
	}
	if p.step == viewChanges {
		return p.changesView(w, h)
	}
	return p.pickerView(w, h)
}

func (p *resultComparison) pair() string {
	if p.drafts != nil {
		return p.drafts.pair()
	}
	return fmt.Sprintf("Before #%d %s After #%d", p.before+1, theme.Symbol("→", "->"), p.after+1)
}

// Keep the scope on a separate line so it survives even at 32 columns.
func (p *resultComparison) scope() string {
	before, after := p.results[p.before].Result.Truncated, p.results[p.after].Result.Truncated
	var side string
	switch {
	case before && after:
		side = "both"
	case before:
		side = "before"
	case after:
		side = "after"
	default:
		return ""
	}
	return lipgloss.NewStyle().Foreground(theme.Active.Warning).Render("Incomplete · " + side + " truncated")
}

func (p *resultComparison) pageSize(h int) int {
	// Keep both result numbers and truncation warnings above the list.
	if p.step == pickKeys && p.scope() != "" {
		h--
	}
	if p.warning != "" {
		h -= 3 // validation feedback at 32 columns
	}
	return max(1, h-5)
}

func (p *resultComparison) pickerView(w, h int) string {
	width := w - 2
	title := components.Bar(w, components.Title("Compare SQL results"), fmt.Sprintf("%d/3", p.step+1))
	prompt, detail := "Choose Before", "Oldest first"
	action, back := "enter select  V SQL  d drafts", ""
	switch p.step {
	case pickAfter:
		prompt, detail = "Choose After", fmt.Sprintf("Before #%d", p.before+1)
		if p.results[p.before].Result.Truncated {
			detail += " truncated"
		}
		back = "  ⌫ back"
	case pickKeys:
		prompt, detail = "Choose key columns", p.pair()
		action, back = "space mark  enter compare", "  ⌫ back"
	}
	pos := fmt.Sprintf("%d/%d", p.cursor+1, p.count())
	lines := []string{components.Across(width, components.Title(prompt), components.Muted(pos)), components.Muted(detail)}
	if p.step == pickKeys && p.scope() != "" {
		lines = append(lines, p.scope())
	}
	page := p.pageSize(h)
	start := max(0, min(p.cursor-page/2, p.count()-page))
	for i := start; i < min(start+page, p.count()); i++ {
		line := p.choice(i, width-2)
		if i == p.cursor {
			line = theme.Symbol("› ", "> ") + line
			line = components.Surface(width, 1, theme.Active.Selected, components.Title(line))
		} else {
			line = "  " + line
		}
		lines = append(lines, line)
	}
	if p.warning != "" {
		warning := lipgloss.NewStyle().Foreground(theme.Active.Warning)
		lines = append(lines, warning.Render(ansi.Wrap(p.warning, width, "")))
	}
	body := components.Surface(w, h-3, theme.Active.Sidebar, " "+strings.Join(lines, "\n "))
	return strings.Join([]string{title, body, components.Bar(w, action, ""), components.Bar(w, "↑↓ move"+back+"  esc close", "")}, "\n")
}

func (p *resultComparison) choice(i, width int) string {
	if p.step == pickKeys {
		mark := "[ ] "
		if p.keys[i] {
			mark = "[x] "
		}
		name := p.results[p.before].Result.Columns[i]
		return fmt.Sprintf("%s#%d  %s", mark, i+1, strconv.Quote(fmt.Sprintf("%.256s", name)))
	}
	r := p.results[i]
	size := db.RowCountLabel(len(r.Result.Rows))
	if r.Result.Truncated {
		size += " truncated"
	}
	sql := render.Cell(fmt.Sprintf("%.256s", r.Query))
	label := fmt.Sprintf("#%d  %s", i+1, sql)
	return components.Across(width, ansi.Truncate(label, width-len(size)-2, "…"), size)
}

// Quote only the visible prefix during navigation. Enter uses the full cell.
// A missing match on a truncated side could be beyond the retained rows.
func comparisonValue(row rowdata.Row, col int, truncated bool, width int) string {
	switch {
	case row == nil && truncated:
		return "<unknown>"
	case row == nil:
		return "<missing>"
	case row[col] == nil:
		return "NULL"
	}
	raw := *row[col]
	if width > 0 && len(raw) > width*8 {
		return strings.TrimSuffix(strconv.Quote(fmt.Sprintf("%.*s", width*2, raw)), "\"") + "…"
	}
	return strconv.Quote(raw)
}

func (p *resultComparison) summary(width int) string {
	d := p.diff
	changed, removed, added := len(d.Changed), len(d.Removed), len(d.Inserted)
	unknown := len(d.UnmatchedBefore) + len(d.UnmatchedAfter)
	counts := fmt.Sprintf("~ %d changed   - %d removed   + %d added   ? %d unmatched   = %d same", changed, removed, added, unknown, d.UnchangedCount)
	if len(counts) > width {
		counts = fmt.Sprintf("~%d -%d +%d ?%d =%d", changed, removed, added, unknown, d.UnchangedCount)
	}
	return counts
}

const compactComparison = 56

// Leave room for neighboring keys above the field comparison on taller
// terminals. Compact layouts spend the extra lines on stacked values.
func (p *resultComparison) overviewSize(w, h int) int {
	if w < compactComparison || h < 15 {
		return 1
	}
	return min(7, len(p.rows), h/4)
}

func (p *resultComparison) fieldPage(w, h int) int {
	// Title, counts, row overview and two help lines. Wide layouts have
	// one column header, compact ones use three lines per field.
	room := h - 4 - p.overviewSize(w, h)
	if p.diff.Truncated {
		room--
	}
	if w < compactComparison {
		return max(1, room/3)
	}
	return max(1, room-1)
}

func (p *resultComparison) changesView(w, h int) string {
	width := w - 2
	title := components.Bar(w, components.Title("Compare"), p.pair())
	if p.drafts != nil {
		title = components.Bar(w, components.Title(p.pair()), "Results")
	}
	lines := []string{components.Muted(p.summary(width))}
	if p.diff.Truncated {
		lines = append(lines, p.scope())
	}
	hint, field := "←→ rows  ↑↓ fields  enter full", ""
	if len(p.rows) == 0 {
		lines = append(lines, "", "No differences in shown rows")
		hint = fmt.Sprintf("%d unchanged", p.diff.UnchangedCount)
	} else {
		row := p.rows[p.row]
		field = fmt.Sprintf("field %d/%d", p.field+1, len(p.keys))
		n := p.overviewSize(w, h)
		first := max(0, min(p.row-n/2, len(p.rows)-n))
		for i := first; i < first+n; i++ {
			r := p.rows[i]
			header := r.kind + "  " + p.identity(r, width)
			if i == p.row {
				pos := fmt.Sprintf("%d/%d", p.row+1, len(p.rows))
				header = theme.Symbol("› ", "> ") + ansi.Truncate(header, width-len(pos)-4, "…")
				lines = append(lines, components.Across(width, components.Title(header), pos))
			} else {
				lines = append(lines, components.Muted("  "+header))
			}
		}
		if w >= compactComparison {
			lines = append(lines, components.Muted(comparisonColumns(width, "    Field", "Before", "After")))
		}
		page := p.fieldPage(w, h)
		start := max(0, min(p.field-page/2, len(p.keys)-page))
		for i := start; i < min(start+page, len(p.keys)); i++ {
			lines = append(lines, p.fieldView(row, i, width))
		}
	}
	body := components.Surface(w, h-3, theme.Active.Bg, " "+strings.Join(lines, "\n "))
	back := components.Bar(w, "⌫ keys  esc close", field)
	return strings.Join([]string{title, body, components.Bar(w, hint, ""), back}, "\n")
}

func (p *resultComparison) identity(r comparisonRow, width int) string {
	row := r.Before
	if row == nil {
		row = r.After
	}
	var pairs []string
	for col, key := range p.keys {
		if key {
			name := render.Cell(fmt.Sprintf("%.128s", p.diff.Columns[col]))
			pair := name + "=" + comparisonValue(row, col, false, width)
			pairs = append(pairs, pair)
			width -= ansi.StringWidth(pair) + 2
			if width <= 0 {
				break
			}
		}
	}
	return strings.Join(pairs, ", ")
}

func comparisonColumns(width int, label, before, after string) string {
	field := min(width/3, 28)
	value := (width - field - 4) / 2
	pad := func(s string, n int) string {
		s = ansi.Truncate(s, n, "…")
		return s + strings.Repeat(" ", max(0, n-ansi.StringWidth(s)))
	}
	return pad(label, field) + "  " + pad(before, value) + "  " + ansi.Truncate(after, value, "…")
}

func (p *resultComparison) fieldView(r comparisonRow, col, width int) string {
	return p.labeledField(r, col, width, "Before", "After")
}

func (p *resultComparison) labeledField(r comparisonRow, col, width int, left, right string) string {
	cursor, mark := "  ", "  "
	if col == p.field {
		cursor = theme.Symbol("› ", "> ")
	}
	if p.keys[col] {
		mark = "# "
	} else if _, changed := slices.BinarySearch(r.Columns, col); changed {
		mark = "~ "
	}
	name := cursor + mark + render.Cell(fmt.Sprintf("%.256s", p.diff.Columns[col]))
	before := comparisonValue(r.Before, col, p.diff.BeforeTruncated, width)
	after := comparisonValue(r.After, col, p.diff.AfterTruncated, width)
	var lines []string
	if width+2 < compactComparison {
		lines = []string{name, fmt.Sprintf("  %-6s  %s", left, before), fmt.Sprintf("  %-6s  %s", right, after)}
	} else {
		lines = []string{comparisonColumns(width, name, before, after)}
	}
	if col == p.field {
		lines[0] = components.Surface(width, 1, theme.Active.Selected, components.Title(lines[0]))
	}
	return strings.Join(lines, "\n ")
}
