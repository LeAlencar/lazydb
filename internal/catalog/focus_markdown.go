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
	return out.String()
}
