package tui

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/lealencar/lazydb/internal/catalog"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/theme"
	"github.com/lealencar/lazydb/internal/tui/components"
)

func (m Model) environmentPage() int { return max(1, m.height-6) }

func (m Model) environmentLines(raw []string) []string {
	var lines []string
	for _, s := range raw {
		lines = append(lines, strings.Split(ansi.Hardwrap(render.Cell(s), max(1, m.width-2), true), "\n")...)
	}
	return lines
}

func (m *Model) scrollEnvironment(key string, raw []string) {
	page := m.environmentPage()
	p := m.environments
	p.offset = planMove(key, p.offset, page, len(m.environmentLines(raw))-page)
}

func environmentName(c config.Connection, prod bool) string {
	if c.Name == "" {
		return "—"
	}
	if config.ValidateConnectionName(c.Name) != nil {
		return "Invalid profile"
	}
	if prod {
		return "PROD " + render.Cell(c.Name)
	}
	return "Non-prod " + render.Cell(c.Name)
}

func (p *environmentReview) profileLines() []string {
	var lines []string
	for i, c := range p.req.profiles {
		name := environmentName(c, p.production[i])
		if c.SSH != nil {
			name += " via SSH"
		}
		lines = append(lines, environmentSides[i]+"  "+name)
		if t := p.req.targets[i]; t.id != "" {
			lines = append(lines, fmt.Sprintf("  %s · %s @ %s · schema %s", t.driver, t.database, t.host, t.schema))
		}
	}
	return lines
}

func (p *environmentReview) catalogLines() []string {
	return append(p.profileLines(), "Catalog only. No application rows.")
}

func (p *environmentReview) reviewLines() []string {
	lines := p.profileLines()
	lines = append(lines, fmt.Sprintf("Read-only · %d rows per side", environmentLimit), "Keys  "+strings.Join(p.req.keys, ", "))
	if mask := p.req.mask.Labels(); len(mask) > 0 {
		lines = append(lines, "Mask  "+strings.Join(mask, ", "))
	}
	return append(lines, strings.Split(p.req.sql, "\n")...)
}

func (p *environmentReview) schemaCount() int {
	return 1 + len(p.schema.From.Issues) + len(p.schema.To.Issues) + len(p.schema.Changes)
}

// Keep catalog warnings navigable alongside the redacted change records.
// The first item always describes both resolved targets, even for no changes.
func (p *environmentReview) schemaEntry(i int) (string, *catalog.Change) {
	if i == 0 {
		return "Targets and visibility", nil
	}
	i--
	for side, s := range []catalog.Schema{p.schema.From, p.schema.To} {
		if i < len(s.Issues) {
			v := s.Issues[i]
			return fmt.Sprintf("%s %s · %s %q · %s", environmentSides[side], v.Status, v.Kind, v.Object, v.Message), nil
		}
		i -= len(s.Issues)
	}
	c := &p.schema.Changes[i]
	label := strings.ReplaceAll(c.Change, "_", " ") + " " + c.Kind + " " + strconv.Quote(c.Object)
	if c.Name != "" {
		label += "." + strconv.Quote(c.Name)
	}
	return label, c
}

func (p *environmentReview) schemaDetail() []string {
	if p.cursor == 0 {
		lines := append(p.profileLines(), fmt.Sprintf("Visible objects · From %d · To %d", p.schema.From.Objects, p.schema.To.Objects))
		if p.schema.DifferentDialects {
			lines = append(lines, "Different dialects. Only shared fields are compared.")
		}
		return append(lines, "Permissions can hide objects. Review both issue lists.")
	}
	title, c := p.schemaEntry(p.cursor)
	lines := []string{title}
	if c == nil {
		return lines
	}
	fields := c.Fields
	if c.Before == nil {
		fields = slices.Sorted(maps.Keys(c.After))
	}
	if c.After == nil {
		fields = slices.Sorted(maps.Keys(c.Before))
	}
	for _, name := range fields {
		lines = append(lines, name)
		for i, props := range []catalog.Properties{c.Before, c.After} {
			if props != nil {
				b, _ := json.Marshal(props[name])
				lines = append(lines, "  "+environmentSides[i]+"  "+string(b))
			}
		}
	}
	return lines
}

func (p *environmentReview) summary(width int) string {
	var flags []string
	if p.schema.Partial {
		flags = append(flags, "Partial schema")
	}
	if p.schema.DifferentDialects {
		flags = append(flags, "Mixed dialects")
	}
	if d := p.result.diff; d != nil && d.Truncated {
		side := "both"
		if !d.AfterTruncated {
			side = "From"
		} else if !d.BeforeTruncated {
			side = "To"
		}
		flags = append(flags, side+" truncated")
	}
	s := strings.Join(flags, " · ")
	if ansi.StringWidth(s) > width {
		s = strings.Replace(s, "Mixed dialects", "Mixed", 1)
		s = strings.Replace(s, "Partial schema", "Partial", 1)
		s = strings.ReplaceAll(s, " · ", " ")
	}
	return s
}

func (m Model) environmentView() string {
	p := m.environments
	w, page := m.width-2, m.environmentPage()
	title, action, back := "Compare environments", "↑↓ move   enter select", "esc back   ctrl+k close"
	var body, raw []string
	list := func(n, size int, label func(int) string) {
		start := max(0, min(p.cursor-size/2, n-size))
		for i := start; i < min(n, start+size); i++ {
			s := render.Cell(label(i))
			if i == p.cursor {
				body = append(body, components.Surface(w, 1, theme.Active.Selected, components.Title(theme.Symbol("› ", "> ")+s)))
			} else {
				body = append(body, "  "+s)
			}
		}
	}
	switch {
	case p.cancel != nil:
		title, action = "Reading schemas", "esc cancel"
		if p.req.sql != "" {
			title = "Reading keyed rows"
		}
	case p.detail != nil:
		title, raw, action = "Details", p.detail, "↑↓ scroll   enter back"
	case p.step == envFrom || p.step == envTo:
		title = "Choose " + environmentSides[p.step] + " profile"
		list(len(m.cfg.Connections), page, func(i int) string {
			c := m.cfg.Connections[i]
			return environmentName(c, c.Production)
		})
	case p.step == envProfiles:
		title, action = "Compare default schemas?", "↑↓ scroll   enter read schemas"
		raw = p.catalogLines()
	case p.step == envSchema:
		title, action = "Schema differences", "↑↓ move  enter detail  d data"
		body = append(body, fmt.Sprintf("%d changes · %d issues", len(p.schema.Changes), p.schemaCount()-1-len(p.schema.Changes)))
		list(p.schemaCount(), page-1, func(i int) string { label, _ := p.schemaEntry(i); return label })
		back = "esc profiles   ctrl+k close"
	case p.step == envKeys:
		title, action = "Keyed data · active draft", "tab field  enter review"
		body = append(body, "Comma-separated labels")
		for i, label := range []string{"Keys  ", "Mask  "} {
			prefix := "  "
			if i == p.field {
				prefix = theme.Symbol("› ", "> ")
			}
			s := render.Cell(p.input[i])
			body = append(body, prefix+label+ansi.TruncateLeft(s, max(0, ansi.StringWidth(s)-w+10), "…"))
		}
		body = append(body, "Mask is optional", fmt.Sprintf("Up to %d rows per side", environmentLimit))
		back = "ctrl+u clear  esc schema"
	case p.step == envReview:
		title, action, raw = "Review SQL and keys", "↑↓ scroll  ctrl+y run both", p.reviewLines()
	case p.step == envResults:
		title, action = "Keyed data", "←→ rows  ↑↓ fields  enter full"
		body = p.dataLines(w, page)
		back = "esc schema   ctrl+k close"
	}
	if raw != nil {
		lines := m.environmentLines(raw)
		start := min(p.offset, max(0, len(lines)-page))
		end := min(len(lines), start+page)
		body = lines[start:end]
		if p.step == envReview && p.detail == nil && end < len(lines) {
			action = "↓ read SQL and keys to the end"
		}
		if len(lines) > page {
			back = fmt.Sprintf("esc back   lines %d-%d/%d", start+1, end, len(lines))
		}
	}
	scope := "Independent reads"
	timing := ""
	if flags := p.summary(w); flags != "" {
		scope, timing = flags, scope
		title = ansi.Truncate(title, w-19, "…")
	}
	header := []string{components.Bar(m.width, components.Title(title), timing)}
	for i, c := range p.req.profiles {
		name := environmentSides[i] + "  " + environmentName(c, p.production[i])
		t := p.req.targets[i]
		if t.id != "" {
			name += " · " + render.Cell(t.driver+" "+t.database+" @ "+t.host+" · schema "+t.schema)
		}
		header = append(header, components.Bar(m.width, name, ""))
	}
	header = append(header, components.Bar(m.width, scope, ""),
		components.Surface(m.width, page, theme.Active.Bg, " "+strings.Join(body, "\n ")),
		components.Bar(m.width, action, ""), components.Bar(m.width, back, ""))
	return strings.Join(header, "\n")
}

func (p *environmentReview) dataLines(w, page int) []string {
	r := &p.result
	lines := []string{r.summary(w), "From " + db.RowCountLabel(p.counts[0]) + " · To " + db.RowCountLabel(p.counts[1])}
	if len(r.rows) == 0 {
		return append(lines, "No differences in shown rows")
	}
	row := r.rows[r.row]
	lines = append(lines, fmt.Sprintf("%d/%d %s  %s", r.row+1, len(r.rows), row.kind, r.identity(row, w)))
	n := 1
	if w+2 >= compactComparison {
		lines = append(lines, components.Muted(comparisonColumns(w, "    Field", "From", "To")))
		n = max(1, page-len(lines))
	}
	first := max(0, min(r.field-n/2, len(r.keys)-n))
	for i := first; i < min(len(r.keys), first+n); i++ {
		lines = append(lines, r.labeledField(row, i, w, "From", "To"))
	}
	return lines
}
