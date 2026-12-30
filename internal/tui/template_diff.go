package tui

import (
	"fmt"
	"strings"

	"github.com/lealencar/lazydb/internal/render"
	"github.com/lealencar/lazydb/internal/reporttemplate"
)

// Show the full source, including unchanged context. Use a single replacement
// hunk between the common prefix and suffix to bound work for long templates.
// Split before display escaping so CRLF and a final newline stay observable.
func versionDiff(current, selected string) []string {
	lines := parameterChanges(current, selected)
	old, next := strings.Split(current, "\n"), strings.Split(selected, "\n")
	lines = append(lines, "--- current SQL", "+++ selected SQL", fmt.Sprintf("@@ -1,%d +1,%d @@", len(old), len(next)))
	first := 0
	for first < min(len(old), len(next)) && old[first] == next[first] {
		first++
	}
	tail := 0
	for tail < min(len(old), len(next))-first && old[len(old)-tail-1] == next[len(next)-tail-1] {
		tail++
	}
	add := func(prefix string, part []string) {
		for _, line := range part {
			lines = append(lines, prefix+render.Cell(line))
		}
	}
	add("  ", old[:first])
	add("- ", old[first:len(old)-tail])
	add("+ ", next[first:len(next)-tail])
	add("  ", next[len(next)-tail:])
	return lines
}

func parameterChanges(current, selected string) []string {
	before, err1 := reporttemplate.Parse("current", current)
	after, err2 := reporttemplate.Parse("selected", selected)
	if err1 != nil || err2 != nil {
		return []string{"Parameter comparison unavailable. Check typed markers."}
	}
	lines := []string{"Parameter changes"}
	changed := func(prefix string, from, to []reporttemplate.Parameter) {
		types := make(map[string]string, len(to))
		for _, p := range to {
			types[p.Name] = p.Type
		}
		for _, p := range from {
			if types[p.Name] != p.Type {
				lines = append(lines, prefix+p.Name+" ("+p.Type+")")
			}
		}
	}
	changed("- ", before.Parameters, after.Parameters)
	changed("+ ", after.Parameters, before.Parameters)
	if len(lines) == 1 {
		lines[0] += "  none"
	}
	return lines
}
