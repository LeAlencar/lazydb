package tui

import (
	"slices"
	"strings"
)

// Zero denotes an absent line on that side. Store raw text so whitespace,
// tabs and control characters are compared before terminal escaping.
type draftLine struct {
	before, after int
	text          string
}

func (l draftLine) changed() bool { return l.before == 0 || l.after == 0 }

// Pair equal lines by occurrence and use the longest increasing sequence of
// right-hand positions as anchors. Repeated lines can admit several valid
// alignments. Keep the work O(n log n) even for thousands of identical lines.
func compareDraftLines(left, right string) []draftLine {
	a, b := strings.Split(left, "\n"), strings.Split(right, "\n")
	positions := make(map[string][]int, len(b))
	for i, line := range b {
		positions[line] = append(positions[line], i)
	}
	type match struct{ i, j, prev int }
	var matches []match
	var tails []int
	for i, line := range a {
		pos := positions[line]
		if len(pos) == 0 {
			continue
		}
		j := pos[0]
		positions[line] = pos[1:]
		k, _ := slices.BinarySearchFunc(tails, j, func(idx, target int) int { return matches[idx].j - target })
		prev := -1
		if k > 0 {
			prev = tails[k-1]
		}
		matches = append(matches, match{i, j, prev})
		if k == len(tails) {
			tails = append(tails, 0)
		}
		tails[k] = len(matches) - 1
	}
	var anchors []match
	if len(tails) > 0 {
		for k := tails[len(tails)-1]; k >= 0; k = matches[k].prev {
			anchors = append(anchors, matches[k])
		}
		slices.Reverse(anchors)
	}
	lines := make([]draftLine, 0, len(a)+len(b)-len(anchors))
	i, j := 0, 0
	for _, pair := range append(anchors, match{i: len(a), j: len(b)}) {
		for ; i < pair.i; i++ {
			lines = append(lines, draftLine{i + 1, 0, a[i]})
		}
		for ; j < pair.j; j++ {
			lines = append(lines, draftLine{0, j + 1, b[j]})
		}
		if i < len(a) {
			lines = append(lines, draftLine{i + 1, j + 1, a[i]})
			i++
			j++
		}
	}
	return lines
}
