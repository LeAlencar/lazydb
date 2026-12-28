package catalog

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/lealencar/lazydb/internal/db"
)

const MaxGlossaryTerm = 256

var ErrGlossaryBudget = errors.New("context budget too small for glossary metadata, increase the budget")

type GlossaryResult struct {
	Schema    string       `json:"schema"`
	Scope     *Scope       `json:"scope,omitempty"`
	Matches   []Annotation `json:"matches"`
	Total     int          `json:"total_matches"`
	Ambiguous bool         `json:"ambiguous"`
	Partial   bool         `json:"partial"`
	Truncated bool         `json:"truncated"`
	Budget    int          `json:"budget"`
	Estimated int          `json:"estimated_tokens"`
}

func ValidGlossaryTerm(term string) bool {
	return strings.TrimSpace(term) != "" && utf8.ValidString(term) && utf8.RuneCountInString(term) <= MaxGlossaryTerm
}

// Resolve against the inspected catalog only. Focus may further restrict
// this to tables reachable by complete keys. An annotation never triggers
// a lookup, even when it documents a relationship.
func (notes Annotations) visible(ctx context.Context, s Snapshot, positions map[int]int) ([]Annotation, error) {
	if len(notes) == 0 {
		return nil, ctx.Err()
	}
	visible := make(map[annotationKey]bool)
	for i, t := range s.Tables {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if _, ok := positions[i]; positions != nil && !ok {
			continue
		}
		visible[annotationKey{t.Name, ""}] = true
		for _, c := range t.Columns {
			visible[annotationKey{t.Name, c.Name}] = true
		}
	}

	var entries []Annotation
	for k, a := range notes {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !visible[k] {
			continue
		}
		// Copy only whole, visible links. Never mutate shared policy slices.
		links := a.Relationships
		a.Relationships = nil
		for _, link := range links {
			target := Name{a.Schema, link.TargetTable}
			valid := true
			for j, col := range link.Columns {
				if !visible[annotationKey{k.Name, col}] || !visible[annotationKey{target, link.Targets[j]}] {
					valid = false
					break
				}
			}
			if valid {
				a.Relationships = append(a.Relationships, link)
			}
		}
		if a.Description != "" || len(a.Terms)+len(a.Relationships) != 0 {
			entries = append(entries, a)
		}
	}
	slices.SortFunc(entries, func(a, b Annotation) int {
		return cmp.Or(cmp.Compare(a.Table, b.Table), cmp.Compare(a.Column, b.Column))
	})
	return entries, ctx.Err()
}

// Exact names and synonyms outrank substrings, followed by prose. A
// subject appears once even if several of its terms match.
func (a Annotation) rank(query string) int {
	rank := 0
	prose := func(s string) {
		if rank == 0 && strings.Contains(foldTerm(s), query) {
			rank = 1
		}
	}
	name := func(s string) {
		key := foldTerm(s)
		if key == query {
			rank = 3
		} else if strings.Contains(key, query) {
			rank = max(rank, 2)
		}
	}
	for _, t := range a.Terms {
		name(t.Name)
		for _, alias := range t.Synonyms {
			name(alias)
		}
		prose(t.Definition)
		prose(t.Metric)
	}
	prose(a.Description)
	for _, r := range a.Relationships {
		prose(r.Description)
	}
	return rank
}

// SearchGlossary applies both the normal detailed table cap and a match
// cap. Only the scoped, validated subjects can affect ranking or totals.
func SearchGlossary(ctx context.Context, pool db.Backend, schema, table string, depth, limit int, term string, opts FocusOptions) (GlossaryResult, error) {
	if !ValidGlossaryTerm(term) || opts.Budget < 1 {
		return GlossaryResult{}, errors.New("expected a glossary term and a positive budget")
	}
	s, err := inspect(ctx, pool, schema, table, depth, limit, true)
	if err != nil {
		return GlossaryResult{}, err
	}
	entries, err := opts.Annotations.visible(ctx, s, nil)
	if err != nil {
		return GlossaryResult{}, err
	}
	query := foldTerm(term)
	var ranked [4][]Annotation
	for _, a := range entries {
		if err := ctx.Err(); err != nil {
			return GlossaryResult{}, err
		}
		if rank := a.rank(query); rank > 0 {
			ranked[rank] = append(ranked[rank], a)
		}
	}
	matches := slices.Concat(ranked[3], ranked[2], ranked[1])
	r := GlossaryResult{
		Schema: s.Schema, Scope: s.Scope, Total: len(matches), Ambiguous: len(matches) > 1,
		Partial: s.Partial || s.Truncated, Budget: opts.Budget,
	}
	// Fit a prefix of complete subjects, including all paired columns.
	// Even an empty result must fit with its counts and final newline.
	var best GlossaryResult
	for lo, hi := 0, min(limit, len(matches)); lo <= hi; {
		if err := ctx.Err(); err != nil {
			return GlossaryResult{}, err
		}
		n := (lo + hi) / 2
		r.Matches = matches[:n]
		if n == 0 {
			r.Matches = []Annotation{}
		}
		r.Truncated = s.Truncated || n < r.Total
		r.Estimated = 0
		r.Estimated = measuredSize(&r, opts.Markdown)
		if r.Estimated <= r.Budget {
			best, lo = r, n+1
		} else {
			hi = n - 1
		}
	}
	if best.Matches == nil {
		return GlossaryResult{}, ErrGlossaryBudget
	}
	return best, ctx.Err()
}
