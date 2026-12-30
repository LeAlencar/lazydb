package tui

import (
	"cmp"
	"math"
	"slices"
	"sort"
	"strings"

	"github.com/sahilm/fuzzy"
)

// Rank only registered commands, before the (potentially large) catalog is
// appended. Tabs keep their numbered slots and the current tab stays selected.
// New actions are neutral until explicitly preferred for a particular focus.
func (m Model) rankCommands(commands []paletteEntry) {
	// Keep the adjustment small relative to fuzzy's word boundary bonus (20).
	const (
		related  = 6
		focused  = 10
		selected = 14
	)
	rank := make(map[string]int)
	prefer := func(score int, actions ...string) {
		for _, action := range actions {
			rank[action] = score
		}
	}
	// Never suggest running SQL, writing files, editing data or discarding
	// state just because the associated panel is focused.
	prefer(-focused, "statement", "edit", "buffer-save", "buffer-close", "external-editor",
		"reconnect", "reset-layout", "clear", "star")

	switch {
	case m.activePanel == panelQuery && !m.queryeditor.Browsing():
		prefer(related, "buffer-new", "buffer-open", "compare-results", "results")
		if m.cfg.History {
			prefer(related, "history")
		}
		if len(m.buffers) > 1 {
			prefer(focused, "buffer-switch", "buffer-other")
		}
		prefer(focused, "complete", "format")
		if m.queryeditor.HasSelection() {
			prefer(selected, "format")
		}
	case m.activePanel == panelQuery:
		prefer(related, "column-profile", "sample-overview", "results")
		prefer(focused, "columns", "record", "record-close", "compare-results")
		prefer(selected, "result-sql", "record-field")
	case m.activePanel == panelMain && m.tableview.TableName() != "":
		prefer(related, "view", "relationships", "diagram", "trail")
		if m.tableview.DataActive() {
			prefer(related, "column-profile", "sample-overview", "page")
			prefer(focused, "filter", "filters", "columns", "preview")
		}
		prefer(selected, "record-field", "record", "record-close")
	default:
		prefer(related, "global", "sql")
		if m.pool != nil {
			prefer(focused, "catalog", "favorites")
		} else {
			prefer(focused, "connect")
		}
	}
	for i := range commands {
		commands[i].priority = rank[commands[i].action]
		commands[i].position = m.palette.position(commands[i])
	}
	slices.SortStableFunc(commands, func(a, b paletteEntry) int {
		if a.position != b.position {
			if a.position == 0 {
				return 1
			}
			if b.position == 0 {
				return -1
			}
			return cmp.Compare(a.position, b.position)
		}
		return cmp.Compare(b.priority, a.priority)
	})
}

func (p *switcher) commandMatches() fuzzy.Matches {
	hits := fuzzy.FindNoSort(p.filter, p.labels)
	for i := range hits {
		hit := &hits[i]
		e := &p.source[hit.Index]
		if strings.EqualFold(p.filter, e.keyword) || strings.EqualFold(p.filter, e.title) {
			hit.Score = math.MaxInt
		} else {
			hit.Score += e.priority
		}
	}
	// Keep source order for ties, including export formats and catalog names.
	sort.Stable(hits)
	return hits
}

// Background replies may add or remove actions while the user is navigating.
// Follow the displayed command and target, never a row number or SQL payload.
func (p *switcher) restoreCommand(previous paletteEntry, current int) {
	for i, e := range p.filtered() {
		if e.action == previous.action && e.tab == previous.tab && e.table == previous.table &&
			e.isView == previous.isView && (e.action == "tab" || e.title == previous.title) {
			p.row = i
			return
		}
	}
	// A vanished match must not turn a pending Enter into a write or run.
	// Return to the current tab if the replacement would be a risky command.
	if p.filter != "" && (len(p.entries) == 0 || p.entries[0].priority >= 0) {
		p.row = 0
		return
	}
	p.filter, p.row = "", current
}
