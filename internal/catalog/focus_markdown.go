package catalog

import (
	"fmt"
	"strings"
)

// Code spans keep links, HTML and headings inert. Escape every backtick,
// including consecutive runs, and keep data on a single line.
func literal(s string) string {
	s = strings.ReplaceAll(singleLine(s), "`", `\u0060`)
	return "` " + s + " `"
}

func columnList(names []string) string {
	parts := make([]string, len(names))
	for i, name := range names {
		parts[i] = literal(name)
	}
	return strings.Join(parts, ", ")
}

func (r Focused) Markdown() string {
	var out strings.Builder
	fmt.Fprintf(&out, "# Schema %s · %s\n\nFocus %s · depth %d\n\n", literal(r.Schema), literal(r.Driver), literal(r.Scope.Table), r.Scope.Depth)
	if r.Partial {
		out.WriteString("Partial neighborhood · ")
	}
	fmt.Fprintf(&out, "%d of ", len(r.Tables))
	if r.Partial {
		out.WriteString("at least ")
	}
	fmt.Fprintf(&out, "%d tables · truncated %t · partial %t\n\n", r.Total, r.Truncated, r.Partial)
	fmt.Fprintf(&out, "Omitted %d columns, %d foreign keys and %d descriptions · estimated tokens %d / %d\n", r.OmittedColumns, r.OmittedKeys, r.OmittedDescriptions, r.Estimated, r.Budget)
	if r.OmittedGlossary > 0 {
		fmt.Fprintf(&out, "Omitted %d glossary entries\n", r.OmittedGlossary)
	}
	note := func(sensitivity, description string) {
		if sensitivity != "" {
			fmt.Fprintf(&out, " · sensitivity %s", literal(sensitivity))
		}
		if description != "" {
			fmt.Fprintf(&out, " · %s", literal(description))
		}
		out.WriteByte('\n')
	}
	for _, t := range r.Tables {
		fmt.Fprintf(&out, "\n## %s", literal(t.Table))
		if t.View {
			out.WriteString(" (view)")
		}
		note(t.Sensitivity, t.Description)
		out.WriteByte('\n')
		for _, c := range t.Columns {
			fmt.Fprintf(&out, "- %s", literal(c.Name))
			if c.Type != "" {
				fmt.Fprintf(&out, " %s", literal(c.Type))
			}
			if c.Primary {
				out.WriteString(" **PK**")
			}
			if c.Nullable {
				out.WriteString(" nullable")
			}
			note(c.Sensitivity, c.Description)
		}
	}
	if len(r.Keys) > 0 {
		out.WriteString("\n## Foreign keys\n\n")
		for _, k := range r.Keys {
			fmt.Fprintf(&out, "- %s · %s (%s) → %s (%s)\n", literal(k.Name), literal(k.From), columnList(k.Columns), literal(k.To), columnList(k.Targets))
		}
	}
	if len(r.Glossary) > 0 {
		out.WriteString("\n## Business glossary\n")
		writeGlossary(&out, r.Glossary)
	}
	return out.String()
}

func (r GlossaryResult) Markdown() string {
	var out strings.Builder
	fmt.Fprintf(&out, "# Business glossary · %s\n\n", literal(r.Schema))
	if r.Scope != nil {
		fmt.Fprintf(&out, "Focus %s · depth %d\n\n", literal(r.Scope.Table), r.Scope.Depth)
	}
	fmt.Fprintf(&out, "%d of %d matches · ambiguous %t · partial %t · truncated %t · estimated tokens %d / %d\n",
		len(r.Matches), r.Total, r.Ambiguous, r.Partial, r.Truncated, r.Estimated, r.Budget)
	writeGlossary(&out, r.Matches)
	return out.String()
}

func writeGlossary(out *strings.Builder, entries []Annotation) {
	for _, a := range entries {
		fmt.Fprintf(out, "\n### %s", literal(a.Table))
		if a.Column != "" {
			fmt.Fprintf(out, " · column %s", literal(a.Column))
		}
		if a.Sensitivity != "" {
			fmt.Fprintf(out, " · sensitivity %s", literal(a.Sensitivity))
		}
		out.WriteString("\n\n")
		if a.Description != "" {
			fmt.Fprintf(out, "- %s\n", literal(a.Description))
		}
		for _, t := range a.Terms {
			fmt.Fprintf(out, "- %s · %s", literal(t.Name), literal(t.Definition))
			if len(t.Synonyms) > 0 {
				fmt.Fprintf(out, " · synonyms %s", columnList(t.Synonyms))
			}
			if t.Metric != "" {
				fmt.Fprintf(out, " · metric %s", literal(t.Metric))
			}
			out.WriteByte('\n')
		}
		for _, r := range a.Relationships {
			fmt.Fprintf(out, "- Business relationship · %s · (%s) → %s (%s)\n",
				literal(r.Description), columnList(r.Columns), literal(r.TargetTable), columnList(r.Targets))
		}
	}
}
