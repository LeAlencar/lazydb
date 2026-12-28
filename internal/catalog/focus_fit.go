package catalog

import (
	"context"
	"encoding/json"
	"strconv"
)

// Replay a prefix of the ranked metadata. Only cuts between complete
// groups are eligible, never a prefix of a composite key.
type focusStep func(*Focused)

func fit(ctx context.Context, s Snapshot, opts FocusOptions) (Focused, error) {
	edges, err := focusEdges(ctx, &s)
	if err != nil {
		return Focused{}, err
	}
	base := Focused{
		Driver: s.Driver, Schema: s.Schema, Scope: *s.Scope, Total: s.Total, Partial: s.Partial, Truncated: s.Truncated,
		Tables: []FocusTable{}, Keys: []FocusKey{}, Budget: opts.Budget, OmittedKeys: len(edges),
	}
	columns := make(map[columnRef]Column)
	primary := make([][]string, len(s.Tables))
	for i, t := range s.Tables {
		if err := ctx.Err(); err != nil {
			return Focused{}, err
		}
		base.OmittedColumns += len(t.Columns)
		for _, c := range t.Columns {
			columns[columnRef{i, c.Name}] = c
			if c.Primary {
				primary[i] = append(primary[i], c.Name)
			}
		}
	}
	// Description prose is optional. Sensitivity always travels with the
	// subject, even if its longer business description does not fit.
	var steps, descriptions []focusStep
	positions := make(map[int]int)
	addTable := func(i int) {
		pos := len(positions)
		positions[i] = pos
		t := s.Tables[i]
		a := opts.Annotations[annotationKey{t.Name, ""}]
		steps = append(steps, func(r *Focused) {
			r.Tables = append(r.Tables, FocusTable{Table: t.Table, View: t.View, Columns: []FocusColumn{}, Sensitivity: a.Sensitivity})
		})
		if a.Description != "" {
			descriptions = append(descriptions, func(r *Focused) {
				r.Tables[pos].Description = a.Description
				r.OmittedDescriptions--
			})
		}
	}
	next := make([]int, len(s.Tables))
	addColumns := func(i int, names []string) {
		for _, name := range names {
			ref := columnRef{i, name}
			c, ok := columns[ref]
			if !ok {
				continue
			}
			delete(columns, ref) // shared by multiple keys
			pos, col := positions[i], next[i]
			next[i]++
			a := opts.Annotations[annotationKey{s.Tables[i].Name, name}]
			steps = append(steps, func(r *Focused) {
				t := &r.Tables[pos]
				t.Columns = append(t.Columns, FocusColumn{Name: c.Name, Type: c.Type, Nullable: c.Nullable, Primary: c.Primary, Sensitivity: a.Sensitivity})
				r.OmittedColumns--
			})
			if a.Description != "" {
				descriptions = append(descriptions, func(r *Focused) {
					r.Tables[pos].Columns[col].Description = a.Description
					r.OmittedDescriptions--
				})
			}
		}
	}

	addTable(0)
	addColumns(0, primary[0])
	cuts := []int{len(steps)}
	for _, e := range edges {
		if err := ctx.Err(); err != nil {
			return Focused{}, err
		}
		_, from := positions[e.from]
		_, to := positions[e.to]
		if !from && !to {
			// No usable path from the root (e.g. incomplete metadata).
			base.Partial = true
			continue
		}
		for _, i := range []int{e.from, e.to} {
			if _, ok := positions[i]; !ok {
				addTable(i)
				addColumns(i, primary[i])
			}
		}
		addColumns(e.from, e.key.Columns)
		addColumns(e.to, e.key.Targets)
		steps = append(steps, func(r *Focused) {
			r.Keys = append(r.Keys, e.key)
			r.OmittedKeys--
		})
		cuts = append(cuts, len(steps))
	}
	for i, t := range s.Tables {
		if err := ctx.Err(); err != nil {
			return Focused{}, err
		}
		if _, ok := positions[i]; !ok {
			base.Partial = true
			continue
		}
		for _, c := range t.Columns {
			if _, remaining := columns[columnRef{i, c.Name}]; remaining {
				addColumns(i, []string{c.Name})
				cuts = append(cuts, len(steps))
			}
		}
	}
	base.OmittedDescriptions = len(descriptions)
	for _, add := range descriptions {
		steps = append(steps, add)
		cuts = append(cuts, len(steps))
	}
	// Glossary entries follow all catalog columns, so a documented
	// relationship can never point at an omitted table or column.
	entries, err := opts.Annotations.visible(ctx, s, positions)
	if err != nil {
		return Focused{}, err
	}
	for _, a := range entries {
		if len(a.Terms)+len(a.Relationships) == 0 {
			continue
		}
		a.Description, a.Sensitivity = "", "" // already on the subject
		base.OmittedGlossary++
		steps = append(steps, func(r *Focused) {
			r.Glossary = append(r.Glossary, a)
			r.OmittedGlossary--
		})
		cuts = append(cuts, len(steps))
	}
	return fitPrefix(ctx, base, steps, cuts, opts.Markdown)
}

// Probe exponentially, then bisect the last interval. Small budgets never
// serialize the entire catalog, and large ones avoid quadratic work.
func fitPrefix(ctx context.Context, base Focused, steps []focusStep, cuts []int, markdown bool) (Focused, error) {
	var best Focused
	for low, high, probe := -1, len(cuts), 0; low+1 < high; {
		r := base
		for _, add := range steps[:cuts[probe]] {
			if err := ctx.Err(); err != nil {
				return Focused{}, err
			}
			add(&r)
		}
		r.Truncated = base.Truncated || len(r.Tables) < r.Total || r.OmittedColumns+r.OmittedKeys+r.OmittedDescriptions+r.OmittedGlossary > 0
		r.measure(markdown)
		if r.Estimated <= r.Budget {
			best, low = r, probe
		} else {
			high = probe
		}
		if high == len(cuts) {
			probe = min(high-1, 2*low+1)
		} else {
			probe = (low + high) / 2
		}
	}
	if err := ctx.Err(); err != nil {
		return Focused{}, err
	}
	if len(best.Tables) == 0 {
		return Focused{}, ErrBudget
	}
	return best, nil
}

// One estimated token per UTF-8 byte, including escaped text, the estimate
// itself and a final newline. Only the number of decimal digits can change.
func (r *Focused) measure(markdown bool) {
	r.Estimated = 0
	r.Estimated = measuredSize(r, markdown)
}

func measuredSize(r interface{ Markdown() string }, markdown bool) int {
	var size int
	if markdown {
		size = len(r.Markdown())
	} else {
		data, _ := json.Marshal(r) // fixed struct of JSON scalars and slices
		size = len(data) + 1
	}
	// Replace the initial single-digit placeholder, allowing for carries
	// across a power of ten without serializing the whole result again.
	for digits := 1; digits < len(strconv.Itoa(size)); digits++ {
		size++
	}
	return size
}
